package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Organizing imported Suno songs into artists and albums
//
// sunoimport.go brings a song in and can put it on one album that already
// exists. Producers importing a back catalogue want more than that in one go:
// a new artist and a new album named for the batch, some songs on one record
// and some on another, and the rest parked somewhere they will find later — and
// to correct a mis-typed title or a lyric sheet on the way in without losing
// what Suno actually had.
//
// So the window sends one plan: the destinations (an existing album, a new
// album under an existing or new artist, or the "Imported from Suno" holding
// album), and for each import which destination it goes to and its edits.
// Everything that can be checked is checked before anything is written, so a
// plan naming an album that is gone makes nothing. After that each song is
// assigned on its own, and one that fails is reported and leaves the others in
// — a partial result the page can retry, never a half-written destination it
// cannot see.
//
// Repeat-safe like the import: a new artist or album whose name is already
// taken (by an earlier run of this same plan, typically, after a failure) is
// the one used, not a second of the same name, and a song already on an album
// is not put there twice.
// ---------------------------------------------------------------------------

// The holding grouping a producer can keep imported songs under until they are
// sorted: an artist and album of their own, found by name so it is the same
// one every time and the producer can rename neither by accident into a copy.
const (
	sunoSourceArtist  = "Imported from Suno"
	sunoSourceAlbum   = "Suno library"
	sunoSourceSummary = "Songs brought in from your Suno library, kept here to sort later. Not an artist of yours — made by the Suno import."
)

// How each song in a plan went.
const (
	organizeAdded   = "added"   // a new track on its album
	organizeAlready = "already" // on that album before; nothing written
	organizeLeft    = "left"    // not assigned anywhere; still under Suno imports
	organizeFailed  = "failed"
)

// SunoDestination is one place songs in a plan go.
type SunoDestination struct {
	// Key is the plan's own name for it, which assignments refer to.
	Key string `json:"key"`
	// Source is the "Imported from Suno" holding album; the fields below are
	// ignored for it.
	Source bool `json:"source"`
	// ArtistID is an existing artist; empty makes ArtistName (or uses the
	// artist of that name, when there is one).
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	// AlbumID is an existing album; empty makes AlbumName under the artist
	// (or uses that artist's album of that name).
	AlbumID   string `json:"albumId"`
	AlbumName string `json:"albumName"`
	// CoverImportID gives a new album that import's Suno cover, copied.
	CoverImportID string `json:"coverImportId"`
}

// SunoAssignment is where one import goes.
type SunoAssignment struct {
	ImportID string `json:"importId"`
	// Destination is a destination's key; empty leaves it unassigned.
	Destination string         `json:"destination"`
	Edits       SunoTrackEdits `json:"edits"`
}

// SunoOrganizePlan is the whole of what the review page decided.
type SunoOrganizePlan struct {
	Destinations []SunoDestination `json:"destinations"`
	Assignments  []SunoAssignment  `json:"assignments"`
	// KeepInSource also puts every song in the plan on the "Imported from
	// Suno" album, assigned elsewhere or not, so the whole import stays in one
	// place to come back to.
	KeepInSource bool `json:"keepInSource"`
}

// SunoOrganizeItem is one song's outcome.
type SunoOrganizeItem struct {
	ImportID   string `json:"importId"`
	Title      string `json:"title"`
	Outcome    string `json:"outcome"`
	Message    string `json:"message"`
	TrackID    string `json:"trackId"`
	AlbumID    string `json:"albumId"`
	AlbumName  string `json:"albumName"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	// InSource says it is (now) on the "Imported from Suno" album too.
	InSource bool `json:"inSource"`
}

// SunoOrganizedAlbum is a destination as it was resolved.
type SunoOrganizedAlbum struct {
	Key        string `json:"key"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	AlbumID    string `json:"albumId"`
	AlbumName  string `json:"albumName"`
	// NewArtist and NewAlbum say this plan made them, rather than finding
	// them; a made artist has had no interview and the page offers one.
	NewArtist bool `json:"newArtist"`
	NewAlbum  bool `json:"newAlbum"`
	Source    bool `json:"source"`
	Added     int  `json:"added"`
}

// SunoOrganizeReport is the whole plan's outcome.
type SunoOrganizeReport struct {
	Items   []SunoOrganizeItem   `json:"items"`
	Albums  []SunoOrganizedAlbum `json:"albums"`
	Added   int                  `json:"added"`
	Already int                  `json:"already"`
	Left    int                  `json:"left"`
	Failed  int                  `json:"failed"`
}

// OrganizeSunoImports carries out a review page's plan: makes or finds each
// destination, then puts each import on its own, reporting every song. An
// error is a plan that could not start, and then nothing was written.
func (a *App) OrganizeSunoImports(plan SunoOrganizePlan) (SunoOrganizeReport, error) {
	report := SunoOrganizeReport{Items: []SunoOrganizeItem{}, Albums: []SunoOrganizedAlbum{}}
	if a.store == nil {
		return report, errNoStore
	}
	if len(plan.Assignments) == 0 {
		return report, errors.New("choose at least one imported song to organize")
	}

	// Check everything that can be checked, before writing anything.
	dests := map[string]SunoDestination{}
	order := []string{}
	for _, d := range plan.Destinations {
		d.Key = strings.TrimSpace(d.Key)
		d.ArtistName = strings.TrimSpace(d.ArtistName)
		d.AlbumName = strings.TrimSpace(d.AlbumName)
		if d.Key == "" {
			return report, errors.New("every destination needs a key")
		}
		if _, dup := dests[d.Key]; dup {
			return report, fmt.Errorf("two destinations are both called %q", d.Key)
		}
		if !d.Source {
			if err := a.checkDestination(&d); err != nil {
				return report, err
			}
		}
		dests[d.Key] = d
		order = append(order, d.Key)
	}
	used := map[string]bool{}
	for _, as := range plan.Assignments {
		if as.Destination == "" {
			continue
		}
		if _, ok := dests[as.Destination]; !ok {
			return report, fmt.Errorf("a song is sent to %q, which the plan does not describe", as.Destination)
		}
		used[as.Destination] = true
	}

	// Make or find each destination that a song goes to. A destination no
	// song was sent to is not made: an empty album nobody asked for is
	// clutter the producer has to find and delete.
	// Indexes into report.Albums, which grows as destinations are found.
	resolved := map[string]int{}
	source := -1
	resolveSource := func() error {
		if source < 0 {
			got, err := a.sunoSourceAlbum()
			if err != nil {
				return err
			}
			report.Albums = append(report.Albums, got)
			source = len(report.Albums) - 1
		}
		return nil
	}
	for _, key := range order {
		if !used[key] {
			continue
		}
		d := dests[key]
		if d.Source {
			if err := resolveSource(); err != nil {
				return report, err
			}
			resolved[key] = source
			continue
		}
		got, err := a.resolveDestination(d)
		if err != nil {
			// The destinations already made stay, and are reported: they are
			// real, and a retry finds them by name rather than making copies.
			a.organizeChanged()
			return report, err
		}
		report.Albums = append(report.Albums, got)
		resolved[key] = len(report.Albums) - 1
	}
	if plan.KeepInSource {
		if err := resolveSource(); err != nil {
			a.organizeChanged()
			return report, err
		}
	}

	seen := map[string]bool{}
	for _, as := range plan.Assignments {
		id := strings.TrimSpace(as.ImportID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		item := SunoOrganizeItem{ImportID: id}
		imp, err := a.store.sunoImport(id)
		if err != nil {
			item.Outcome, item.Message = organizeFailed, err.Error()
			report.Items = append(report.Items, item)
			continue
		}
		item.Title = imp.Title
		if as.Edits.Title != nil && strings.TrimSpace(*as.Edits.Title) != "" {
			item.Title = strings.TrimSpace(*as.Edits.Title)
		}

		if at, ok := resolved[as.Destination]; ok {
			dest := &report.Albums[at]
			track, already, err := a.assignSunoImport(imp, dest.AlbumID, as.Edits)
			item.AlbumID, item.AlbumName = dest.AlbumID, dest.AlbumName
			item.ArtistID, item.ArtistName = dest.ArtistID, dest.ArtistName
			item.TrackID = track.ID
			switch {
			case err != nil:
				item.Outcome, item.Message = organizeFailed, err.Error()
			case already:
				item.Outcome = organizeAlready
				item.Message = "Already on " + dest.AlbumName + " — nothing was changed."
			default:
				item.Outcome = organizeAdded
				dest.Added++
			}
			if dest.Source {
				item.InSource = err == nil
			}
			// Re-read: the source album below must see the track just made.
			if fresh, err := a.store.sunoImport(id); err == nil {
				imp = fresh
			}
		} else {
			item.Outcome = organizeLeft
			item.Message = "Not assigned. It stays under Suno imports → Imported."
		}

		if plan.KeepInSource && !item.InSource {
			src := &report.Albums[source]
			_, already, err := a.assignSunoImport(imp, src.AlbumID, as.Edits)
			if err != nil {
				msg := "Could not also keep it under " + sunoSourceArtist + ": " + err.Error()
				item.Message = strings.TrimSpace(item.Message + " " + msg)
				if item.Outcome == organizeLeft {
					item.Outcome = organizeFailed
				}
			} else {
				item.InSource = true
				if !already {
					src.Added++
				}
				if item.Outcome == organizeLeft {
					// Kept in the holding album is where it was sent.
					item.Outcome, item.Message = organizeAdded, ""
					if already {
						item.Outcome = organizeAlready
						item.Message = "Already under " + sunoSourceArtist + " — nothing was changed."
					}
					item.AlbumID, item.AlbumName = src.AlbumID, src.AlbumName
					item.ArtistID, item.ArtistName = src.ArtistID, src.ArtistName
				}
			}
		}
		report.Items = append(report.Items, item)
	}

	for _, it := range report.Items {
		switch it.Outcome {
		case organizeAdded:
			report.Added++
		case organizeAlready:
			report.Already++
		case organizeLeft:
			report.Left++
		default:
			report.Failed++
		}
	}
	a.organizeChanged()
	return report, nil
}

func (a *App) organizeChanged() {
	a.store.changed(scopeSunoImports)
	a.store.changed(scopeTracks)
	a.store.changed(scopeAlbums)
	a.store.changed(scopeArtists)
}

// checkDestination validates one destination against the library as it is,
// filling the artist from an existing album. Nothing is written.
func (a *App) checkDestination(d *SunoDestination) error {
	if d.AlbumID != "" {
		album, err := a.store.album(d.AlbumID)
		if err != nil {
			return fmt.Errorf("the album chosen for %q is gone: %w", d.Key, err)
		}
		if d.ArtistID != "" && d.ArtistID != album.ArtistID {
			return fmt.Errorf("%s is not an album of the artist chosen with it", album.Name)
		}
		d.ArtistID = album.ArtistID
		return nil
	}
	if d.AlbumName == "" {
		return errors.New("name the new album")
	}
	if d.ArtistID != "" {
		if _, err := a.store.artist(d.ArtistID); err != nil {
			return fmt.Errorf("the artist chosen for %s is gone: %w", d.AlbumName, err)
		}
		return nil
	}
	if d.ArtistName == "" {
		return fmt.Errorf("choose or name the artist for %s", d.AlbumName)
	}
	return nil
}

// resolveDestination makes or finds a checked destination.
func (a *App) resolveDestination(d SunoDestination) (SunoOrganizedAlbum, error) {
	out := SunoOrganizedAlbum{Key: d.Key}
	if d.AlbumID != "" {
		album, err := a.store.album(d.AlbumID)
		if err != nil {
			return out, err
		}
		out.AlbumID, out.AlbumName, out.ArtistID, out.ArtistName = album.ID, album.Name, album.ArtistID, album.ArtistName
		return out, nil
	}
	artist, made, err := a.findOrMakeArtist(d.ArtistID, d.ArtistName, "")
	if err != nil {
		return out, err
	}
	out.ArtistID, out.ArtistName, out.NewArtist = artist.ID, artist.Name, made
	album, made, err := a.findOrMakeAlbum(artist.ID, d.AlbumName)
	if err != nil {
		return out, err
	}
	out.AlbumID, out.AlbumName, out.NewAlbum = album.ID, album.Name, made
	if made && d.CoverImportID != "" {
		a.coverFromImport(album.ID, d.CoverImportID)
	}
	return out, nil
}

// sunoSourceAlbum finds or makes the "Imported from Suno" holding album.
func (a *App) sunoSourceAlbum() (SunoOrganizedAlbum, error) {
	artist, madeArtist, err := a.findOrMakeArtist("", sunoSourceArtist, sunoSourceSummary)
	if err != nil {
		return SunoOrganizedAlbum{}, err
	}
	album, madeAlbum, err := a.findOrMakeAlbum(artist.ID, sunoSourceAlbum)
	if err != nil {
		return SunoOrganizedAlbum{}, err
	}
	return SunoOrganizedAlbum{Key: "source", Source: true, ArtistID: artist.ID, ArtistName: artist.Name,
		AlbumID: album.ID, AlbumName: album.Name, NewArtist: madeArtist, NewAlbum: madeAlbum}, nil
}

// findOrMakeArtist answers the artist by id, or the one with this name
// (letter case aside), or a new one. A new one has no base style: the
// producer gives it one, or interviews it, afterwards.
func (a *App) findOrMakeArtist(id, name, summary string) (Artist, bool, error) {
	if id != "" {
		artist, err := a.store.artist(id)
		return artist, false, err
	}
	artists, err := a.store.listArtists()
	if err != nil {
		return Artist{}, false, err
	}
	for _, ar := range artists {
		if strings.EqualFold(strings.TrimSpace(ar.Name), name) {
			return ar, false, nil
		}
	}
	made, err := a.SaveArtist(Artist{Name: name, Summary: summary, Inspirations: []Inspiration{}})
	return made, err == nil, err
}

// findOrMakeAlbum answers the artist's album of this name, or a new one.
func (a *App) findOrMakeAlbum(artistID, name string) (Album, bool, error) {
	albums, err := a.store.listAlbums(artistID)
	if err != nil {
		return Album{}, false, err
	}
	for _, al := range albums {
		if strings.EqualFold(strings.TrimSpace(al.Name), name) {
			return al, false, nil
		}
	}
	made, err := a.SaveAlbum(Album{ArtistID: artistID, Name: name})
	return made, err == nil, err
}

// coverFromImport copies an import's Suno cover onto a new album. Best
// effort: an album without a cover is an album, and the import keeps its own
// file either way (the copy is the album's to replace and delete).
func (a *App) coverFromImport(albumID, importID string) {
	imp, err := a.store.sunoImport(importID)
	if err != nil || imp.CoverFile == "" {
		return
	}
	dir, err := artworkDir()
	if err != nil {
		return
	}
	_, _ = a.ImportAlbumArtwork(albumID, filepath.Join(dir, imp.CoverFile))
}
