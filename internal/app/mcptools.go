package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// What an agent can do to this app
//
// The tool surface behind the MCP server: every operation the window has,
// reaching the same bindings (#87). An agent that can read the library, run an
// interview, write a prompt, file the takes and work the bug queue is an agent
// that can do the producer's work, and a tool that did something no button does
// would be a second implementation to keep in step.
//
// The surface is split by domain across the mcptools_*.go files, the way the
// bindings themselves are; this file holds the shared plumbing and the library
// proper. Each tool names the binding it reaches, and a test reflects over App
// to check that nothing exported is left unreached — the only bindings it may
// skip are the ones in mcpNotOffered, each with its reason.
//
// Every tool answers JSON (see mcpResult). Every failure answers as a tool error
// rather than a transport error (see mcpFailure), because "there is no album
// called that" is something the model should read and act on.
// ---------------------------------------------------------------------------

// mcpNotOffered is every binding the server deliberately does not expose, with
// the reason — and the test that checks parity holds it to exactly these. The
// reasons are data rather than a comment because describe_app (#88) reports
// them: an agent documenting the app should say why a page's button has no
// tool, not just that it has none.
//
// Most of them need a window. The server runs with no webview, and a dialog
// nobody can see is a call that never returns; an agent with a path to hand
// over has import_track_file and import_album_artwork, which take it directly.
var mcpNotOffered = map[string]string{
	"PickImageFile":       "opens the desktop's file dialog, which needs a window; import_album_artwork takes the path directly",
	"PickAudioFiles":      "opens the desktop's file dialog, which needs a window; import_track_file and import_album_take take the path directly",
	"ShowWindow":          "raises the window, which the server has none of",
	"OpenURL":             "opens a link in the producer's browser, which is theirs to do",
	"MarkFixesSeen":       "dismisses the fixed-bugs notice, which is the producer's own acknowledgement — the window shows a fix once and clears the flag when they have read it",
	"ListMCPTools":        "lists this server's tools, which is what the protocol's own tools/list already answers",
	"ReportNowPlaying":    "is the window's player telling the app what it is doing; the server has no player, and now_playing reads the answer",
	"PlayerLoad":          "loads a take into the window's speaker, which plays what the window's queue says; the server has no queue, and playlist hands out loopback URLs to play instead",
	"PlayerPlay":          "plays the window's speaker; the server has no player of its own",
	"PlayerPause":         "pauses the window's speaker; the server has no player of its own",
	"PlayerSeek":          "seeks the window's speaker; the server has no player of its own",
	"PlayerStop":          "unloads the window's speaker when its queue is cleared; the server has no player of its own",
	"PlayerVolume":        "reads the window's speaker level; the server has no player of its own",
	"PlayerSetVolume":     "sets how loud the window's speaker plays, which is the producer's ear and their slider to move; the server has no player of its own",
	"PlayerSession":       "is the window's own queue from its last session, read once when the window opens to restore it; the server has no queue, and now_playing says what is playing",
	"ReportPlayerSession": "is the window's player keeping its queue for its next launch; the server has no queue to keep",
	"SetMediaKeys":        "holds the keyboard's media keys and the OS media controls for the window's player, which the server has none of; the window takes them while it is open and releases them when it closes",
	"SaveYouTubeClient":   "takes the producer's Google OAuth secret, which they paste into Settings → YouTube themselves rather than hand to an agent",
	"ConnectYouTube":      "signs in to Google in the producer's browser, which needs the window to open it and the producer to approve it",
	"ConnectYouTubeMusic": "takes the cookies of the producer's signed-in browser, which are their Google sign-in and theirs to paste into Settings → YouTube, not an agent's to handle",
	"DownloadUpdate":      "fetches a new version of the app to install, which is the producer's decision; check_for_update says whether there is one",
	"InstallUpdate":       "runs the installer and closes the window, which is the producer's to do from the update dialog",
	// The app's own sign-ins to remote MCP servers (mcpservers.go, sunomcp.go).
	// list_mcp_servers reads them; everything that signs in, refreshes a token
	// or spends Suno credits stays in the window. A refresh from this process
	// could rotate the refresh token out from under the window's, and the
	// album run asks the producer to approve spending download credits.
	"GetMCPServer":           "reads one server, which list_mcp_servers already answers for all of them",
	"AddMCPServer":           "adds a server the app will send a sign-in to, which is the producer's to decide in Settings → MCP servers",
	"RemoveMCPServer":        "forgets a server and revokes its sign-in, which is the producer's to do in Settings → MCP servers",
	"AuthorizeMCPServer":     "signs in to the server in the producer's browser, which needs the window to open it and the producer to approve it",
	"DisconnectMCPServer":    "revokes the app's sign-in to a server, which is the producer's to do in Settings → MCP servers",
	"RefreshMCPServerTools":  "calls the server with the window's sign-in, and a token refreshed from this process could rotate the window's out from under it; list_mcp_servers answers the tools last read",
	"GetSunoAccount":         "calls Suno with the window's sign-in, for the album dialog to show before credits are spent; an assistant can ask Suno's own server under its own sign-in",
	"StartSunoAlbumRun":      "spends the producer's Suno credits and, when approved in the album's dialog, their download credits — a cost the producer approves there, not one an agent incurs for them",
	"GetSunoAlbumRun":        "reads a run that lives in the window's process, which this server cannot see",
	"CancelSunoAlbumRun":     "stops a run that lives in the window's process, which this server cannot reach",
	"RetrySunoAlbumTracks":   "recovers tracks of a run that lives in the window's process, which this server cannot reach, and may spend the producer's Suno credits — a press they make on the album",
	"GetSunoAlbumSongCounts": "feeds the album's Suno dialog its warning about tracks already made; an assistant reads the same clip record through the Suno browser's matches",
	"BrowseSunoLibrary":      "calls Suno with the window's sign-in, and a token refreshed from this process could rotate the window's out from under it; an assistant can list the library through Suno's own server under its own sign-in",
	"ListSunoCollections":    "calls Suno with the window's sign-in, for BrowseSunoLibrary's reason",
	"CancelSunoImport":       "stops an import that lives in the window's process, which this server cannot reach",
	"ResolveSunoSongMatch":   "answers the question the Suno browser asks about a song it listed through the window's sign-in, which this server cannot list (BrowseSunoLibrary's reason); the producer settles it beside the song",
	"ImportSunoSongs":        "calls Suno with the window's sign-in and, when approved in the import page, spends the producer's download credits — a cost the producer approves there; list_suno_imports and assign_suno_import work on what it imported",
}

// mcpTool is one tool's definition and its implementation together.
//
// Together on purpose: a schema in one list and a switch in another is two
// places to forget, and the failure mode is a tool a client can see and cannot
// call.
type mcpTool struct {
	name        string
	description string
	// binding names the App method(s) this tool reaches, space-separated for
	// the few that compose two. Read by the parity test, and by nothing else:
	// it is documentation that is checked.
	binding string
	// schema is the JSON Schema for the arguments, as the protocol wants it.
	schema map[string]any
	run    func(app *App, args json.RawMessage) map[string]any
	// group is the domain the tool belongs to, stamped by mcpTools from the
	// slice it came in — the Settings panel lists tools under it (#90).
	group string
}

// mcpTools is the whole surface, in the order tools/list offers it: the
// library first, since that is where every task starts, then the files, the
// AI, the bug queue, and the settings.
func mcpTools() []mcpTool {
	var out []mcpTool
	for _, domain := range []struct {
		name  string
		tools []mcpTool
	}{
		{"Library", libraryTools()},
		{"Files and artwork", fileTools()},
		{"AI and interviews", aiTools()},
		{"Bug queue", bugTools()},
		{"Skills, extension and settings", settingsTools()},
	} {
		for _, t := range domain.tools {
			t.group = domain.name
			out = append(out, t)
		}
	}
	return out
}

// MCPToolInfo is one tool as Settings → AI assistants lists it (#90): what a
// connected assistant can do here, in the assistant's own terms.
type MCPToolInfo struct {
	Name        string       `json:"name"`
	Group       string       `json:"group"`
	Description string       `json:"description"`
	Arguments   []MCPToolArg `json:"arguments"`
}

// MCPToolArg is one argument of a tool, read off its schema.
type MCPToolArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// ListMCPTools reports every tool the server offers, from the same list the
// server dispatches through — so a tool that is listed can be called, and one
// that can be called is listed. The window's own read of the surface; an
// assistant asks tools/list.
func (a *App) ListMCPTools() []MCPToolInfo {
	out := []MCPToolInfo{}
	for _, t := range mcpTools() {
		info := MCPToolInfo{
			Name: t.name, Group: t.group, Description: t.description, Arguments: []MCPToolArg{},
		}
		required := map[string]bool{}
		if names, ok := t.schema["required"].([]string); ok {
			for _, name := range names {
				required[name] = true
			}
		}
		properties, _ := t.schema["properties"].(map[string]any)
		// Sorted, because a map's order is not one and the panel should read
		// the same way twice.
		names := make([]string, 0, len(properties))
		for name := range properties {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			property, _ := properties[name].(map[string]any)
			description, _ := property["description"].(string)
			info.Arguments = append(info.Arguments, MCPToolArg{
				Name: name, Description: description, Required: required[name],
			})
		}
		out = append(out, info)
	}
	return out
}

// ---------------------------------------------------------------------------
// Schema helpers
//
// Every argument schema is the same few shapes, and writing them out eighty
// times would bury the differences between tools under the JSON that is the
// same for all of them.
// ---------------------------------------------------------------------------

// object builds an argument schema.
func object(properties map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{
		"type": "object", "properties": properties, "required": required,
	}
}

func text(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func number(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func boolean(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func array(description string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": description, "items": items}
}

// oneOf is a string argument with a closed set of values. Declared as an enum
// so a client can validate before calling, and so the model sees the choices
// rather than guessing at them from prose.
func oneOf(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": description, "enum": values}
}

// messagesSchema is a conversation as every Ask/Extract tool takes it: the
// whole transcript, oldest first, in the shape the window holds it. Sent whole
// on every turn for interview.go's reason — the turn is stateless, so resuming
// is reading a row rather than reviving a session.
func messagesSchema(description string) map[string]any {
	return array(description, object(map[string]any{
		"role": oneOf("who said it", "user", "assistant"),
		"text": text("what was said"),
		"note": text("the app's own note under a reply — a turn that failed, and why. Leave empty."),
		"attachments": array("paths of files sent with this turn, as attach_interview_file returned them",
			text("a path under this app's own directory")),
		"research": text("the music analysis the app ran for this turn. Leave empty; the app fills it."),
	}, "role", "text"))
}

// ---------------------------------------------------------------------------
// Result helpers
// ---------------------------------------------------------------------------

// with decodes the arguments into T and hands them to fn.
//
// Generic so every tool is its own two lines rather than the same five: the
// unmarshal, the error branch and the call are identical across the surface,
// and the one place they could differ — what T is — is the type parameter. A
// decode failure is a tool error, not a transport one: a wrongly typed argument
// is the model's mistake to read and correct.
func with[T any](fn func(app *App, in T) map[string]any) func(*App, json.RawMessage) map[string]any {
	return func(app *App, args json.RawMessage) map[string]any {
		var in T
		if err := json.Unmarshal(args, &in); err != nil {
			return mcpFailure(fmt.Errorf("bad arguments: %w", err))
		}
		return fn(app, in)
	}
}

// The argument shapes that recur across domains. Named once so a tool that
// takes an album id declares it the same way every other one does.
type (
	idArg struct {
		ID string `json:"id"`
	}
	artistArg struct {
		ArtistID string `json:"artistId"`
	}
	albumArg struct {
		AlbumID string `json:"albumId"`
	}
	trackArg struct {
		TrackID string `json:"trackId"`
	}
	noArgs struct{}
)

// answer turns a (value, error) pair into a tool result. Written this way so
// every tool is one line rather than three, and so the error branch is
// impossible to forget.
func answer[T any](value T, err error) map[string]any {
	if err != nil {
		return mcpFailure(err)
	}
	return mcpResult(value)
}

// done is answer for a binding that returns only an error. Something is still
// answered on success — a model reading an empty result cannot tell it from a
// tool that produced nothing.
func done(err error) map[string]any {
	if err != nil {
		return mcpFailure(err)
	}
	return mcpResult(map[string]any{"ok": true})
}

// mcpImage answers a picture as the protocol's image block, so a client that
// shows images to its model shows this one. Text would be the same base64
// wrapped in a data URL — a string the model can only describe the length of.
func mcpImage(dataURL string) map[string]any {
	mime, encoded, err := splitDataURL(dataURL)
	if err != nil {
		return mcpFailure(err)
	}
	return map[string]any{
		"content": []map[string]any{{"type": "image", "data": encoded, "mimeType": mime}},
	}
}

// ---------------------------------------------------------------------------
// The library: artists, albums, tracks, and the app's own account of itself
// ---------------------------------------------------------------------------

func libraryTools() []mcpTool {
	return []mcpTool{
		{
			name: "get_documentation",
			// "At a glance" and "overview" are in here on purpose: a model
			// asked for either searches tool descriptions for the words, and
			// this is the tool it should find (#89).
			description: "AIMusicMaker at a glance — the overview to read first: what this " +
				"application is, what it holds, how its workflow runs, where things live, " +
				"and which tools this server offers.",
			binding: "Documentation",
			schema:  object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				return mcpResult(map[string]any{"documentation": app.Documentation()})
			}),
		},
		{
			name: "library_tree",
			description: "The whole library in one call: every artist with their albums, each album's " +
				"track count and cover. The cheapest way to find a record by name.",
			binding: "LibraryTree",
			schema:  object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				return answer(app.LibraryTree())
			}),
		},
		{
			name: "list_artists",
			description: "Every artist in AIMusicMaker, newest first, with how many albums each has. " +
				"An album or a track can only be reached through its artist.",
			binding: "ListArtists",
			schema:  object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				return answer(app.ListArtists())
			}),
		},
		{
			name: "get_artist",
			description: "One artist with its base technical style and the YouTube references " +
				"the style was decided from.",
			binding: "GetArtist",
			schema:  object(map[string]any{"id": text("the artist id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetArtist(in.ID))
			}),
		},
		{
			name: "save_artist",
			description: "Create or update an artist. Omit id to create. baseStyle is the " +
				"technical breakdown every album under this artist inherits — dense and " +
				"comma-led, not a genre label. The inspirations given replace the ones " +
				"stored; keep each one's id to keep its citation key. An inspiration's " +
				"ranges left out keep the stored ones (and their breakdowns); an empty " +
				"list removes them. Returns the stored record.",
			binding: "SaveArtist",
			schema: object(map[string]any{
				"id":        text("the artist id; omit to create"),
				"name":      text("the artist name"),
				"summary":   text("one line describing who this artist is"),
				"baseStyle": text("the base technical style"),
				"inspirations": array("YouTube or YouTube Music references, each with what it was chosen for",
					object(map[string]any{
						"url":        text("the video or track URL"),
						"title":      text("what it is called"),
						"artist":     text("who performs it, once analyzed"),
						"album":      text("the release it appears on, once analyzed"),
						"artworkUrl": text("its cover art, once analyzed"),
						"id":         text("the inspiration id, to keep its citation key and ranges; omit for a new one"),
						"note":       text("what this reference is here for — or its full analyzed style breakdown"),
						"ranges": array("sections of the video this reference is about; omit to keep the stored ones",
							object(map[string]any{
								"id":           text("the range id, to keep its key and breakdown; omit for a new one"),
								"startSeconds": number("where the section starts, in seconds"),
								"endSeconds":   number("where it ends, in seconds; within the video"),
								"label":        text("the producer's name for the section, e.g. the pre-chorus build"),
							}, "startSeconds", "endSeconds")),
					}, "url")),
			}, "name"),
			run: with(func(app *App, artist Artist) map[string]any {
				return answer(app.SaveArtist(artist))
			}),
		},
		{
			name: "get_inspiration_citation",
			description: "Everything behind one inspiration citation key of an artist — " +
				"[INS-3] for a whole reference, [INS-3a] for a section of it: the one-line " +
				"citation, and for a section its full technical breakdown, with the numbers " +
				"measured from the audio kept apart from the model's interpretation. The " +
				"briefs carry only summaries; this is the full text.",
			binding: "GetInspirationCitation",
			schema: object(map[string]any{
				"artistId": text("the artist id"),
				"key":      text("the citation key, e.g. INS-3a"),
			}, "artistId", "key"),
			run: with(func(app *App, in struct {
				ArtistID string `json:"artistId"`
				Key      string `json:"key"`
			}) map[string]any {
				return answer(app.GetInspirationCitation(in.ArtistID, in.Key))
			}),
		},
		{
			name: "break_down_inspiration_range",
			description: "Fetch one saved range of an artist's inspiration (that section's audio " +
				"only, deleted afterwards), measure it — tempo, key, LUFS, dynamics, spectral " +
				"balance, stereo width — and have the model write the breakdown from the " +
				"numbers and the song's research. Falls back to a research-only breakdown, " +
				"labelled so, when yt-dlp or ffmpeg is missing or the video will not fetch. " +
				"Slow: a minute or more. Returns the inspiration as stored.",
			binding: "BreakDownInspirationRange",
			schema: object(map[string]any{
				"artistId":      text("the artist id"),
				"inspirationId": text("the inspiration id"),
				"rangeId":       text("the range id"),
			}, "artistId", "inspirationId", "rangeId"),
			run: with(func(app *App, in struct {
				ArtistID      string `json:"artistId"`
				InspirationID string `json:"inspirationId"`
				RangeID       string `json:"rangeId"`
			}) map[string]any {
				return answer(app.BreakDownInspirationRange(in.ArtistID, in.InspirationID, in.RangeID))
			}),
		},
		{
			name: "parse_range_times",
			description: "Read a range as a producer types it — m:ss or h:mm:ss, \"1:12–1:48\" in " +
				"start alone, or a link with t= — and check it lies inside the video. " +
				"Returns the start and end in seconds.",
			binding: "ParseRangeTimes",
			schema: object(map[string]any{
				"start":           text("the start, or the whole range"),
				"end":             text("the end; omit when start holds the whole range"),
				"durationSeconds": number("the video's length in seconds; 0 when unknown"),
			}, "start"),
			run: with(func(app *App, in struct {
				Start    string  `json:"start"`
				End      string  `json:"end"`
				Duration float64 `json:"durationSeconds"`
			}) map[string]any {
				return answer(app.ParseRangeTimes(in.Start, in.End, in.Duration))
			}),
		},
		{
			name: "find_inspiration_tracks",
			description: "Find the tracks in a long YouTube or YouTube Music video — a full " +
				"album or a mix: from its chapters, else from a tracklist in its description, " +
				"else by fetching the audio (deleted afterwards) and listening for gaps and " +
				"changes of sound. Returns each track's start, end and title, and where they " +
				"came from. Nothing is saved: add them as the inspiration's ranges with " +
				"save_artist. Listening takes a minute or more on a long video.",
			binding: "FindInspirationTracks",
			schema:  object(map[string]any{"url": text("the link")}, "url"),
			run: with(func(app *App, in struct {
				URL string `json:"url"`
			}) map[string]any {
				return answer(app.FindInspirationTracks(in.URL))
			}),
		},
		{
			name: "probe_inspiration_link",
			description: "Read a YouTube or YouTube Music link's video id and t= start, and ask " +
				"yt-dlp how long the video is (0 when it cannot say).",
			binding: "ProbeInspirationLink",
			schema:  object(map[string]any{"url": text("the link")}, "url"),
			run: with(func(app *App, in struct {
				URL string `json:"url"`
			}) map[string]any {
				return answer(app.ProbeInspirationLink(in.URL))
			}),
		},
		{
			name: "delete_artist",
			description: "Delete an artist and everything under it — albums, tracks and the rows " +
				"naming their files. The audio stays on disk. There is no undo.",
			binding: "DeleteArtist",
			schema:  object(map[string]any{"id": text("the artist id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return done(app.DeleteArtist(in.ID))
			}),
		},
		{
			name:        "list_albums",
			description: "One artist's albums, oldest first — a discography reads forwards.",
			binding:     "ListAlbums",
			schema:      object(map[string]any{"artistId": text("the artist id")}, "artistId"),
			run: with(func(app *App, in artistArg) map[string]any {
				return answer(app.ListAlbums(in.ArtistID))
			}),
		},
		{
			name: "get_album",
			description: "One album, with its own technical style, its cover, its release links " +
				"and how far along it is (tracks written, tracks made).",
			binding: "GetAlbum",
			schema:  object(map[string]any{"id": text("the album id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetAlbum(in.ID))
			}),
		},
		{
			name: "save_album",
			description: "Create or update an album. Omit id to create; a name and an artistId " +
				"are the only requirements. technicalStyle is ONLY what differs from the " +
				"artist's base style — the two are combined when a track prompt is written, " +
				"so repeating the artist's here dilutes it.",
			binding: "SaveAlbum",
			schema: object(map[string]any{
				"id":             text("the album id; omit to create"),
				"artistId":       text("the artist this album belongs to"),
				"name":           text("the album name"),
				"technicalStyle": text("what differs from or adds to the artist's base style"),
				"citations":      text("the inspiration citation lines the record drew on (plan_album's citationNotes); omit to keep the stored ones"),
				"artworkPrompt":  text("what the cover should look like"),
				"appleMusicUrl":  text("the Apple Music link, once the record is out"),
				"spotifyUrl":     text("the Spotify link"),
				"youtubeUrl":     text("the YouTube Music link"),
			}, "artistId", "name"),
			run: with(func(app *App, album Album) map[string]any {
				return answer(app.SaveAlbum(album))
			}),
		},
		{
			name: "delete_album",
			description: "Delete an album, its tracks and the rows naming their files. The audio " +
				"and the cover stay on disk. There is no undo.",
			binding: "DeleteAlbum",
			schema:  object(map[string]any{"id": text("the album id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return done(app.DeleteAlbum(in.ID))
			}),
		},
		{
			name: "import_album",
			description: "Create an album from a folder of finished audio: the album is named after " +
				"the folder unless a name is given, every audio file becomes a track in " +
				"filename order, and each file is filed into the library. With a name and no " +
				"folder, makes an empty album.",
			binding: "ImportAlbum",
			schema: object(map[string]any{
				"artistId": text("the artist the album belongs to"),
				"name":     text("the album name; omit to use the folder's"),
				"dir":      text("an absolute path to the folder of audio; omit for an empty album"),
			}, "artistId"),
			run: with(func(app *App, in struct {
				ArtistID string `json:"artistId"`
				Name     string `json:"name"`
				Dir      string `json:"dir"`
			}) map[string]any {
				return answer(app.ImportAlbum(in.ArtistID, in.Name, in.Dir))
			}),
		},
		{
			name: "get_album_style",
			description: "The combined technical style a track on this album should be written " +
				"against: the artist's base style, then the album's own. This is what to " +
				"write a Suno prompt from.",
			binding: "GetAlbum GetArtist",
			schema:  object(map[string]any{"albumId": text("the album id")}, "albumId"),
			run: with(func(app *App, in albumArg) map[string]any {
				album, err := app.GetAlbum(in.AlbumID)
				if err != nil {
					return mcpFailure(err)
				}
				artist, err := app.GetArtist(album.ArtistID)
				if err != nil {
					return mcpFailure(err)
				}
				return mcpResult(map[string]any{
					"artist":        artist.Name,
					"album":         album.Name,
					"baseStyle":     artist.BaseStyle,
					"albumStyle":    album.TechnicalStyle,
					"combinedStyle": combinedStyle(artist, album),
					"inspirations":  artist.Inspirations,
				})
			}),
		},
		{
			name:        "list_tracks",
			description: "One album's tracks in running order, with their prompts, lyrics and files.",
			binding:     "ListTracks",
			schema:      object(map[string]any{"albumId": text("the album id")}, "albumId"),
			run: with(func(app *App, in albumArg) map[string]any {
				return answer(app.ListTracks(in.AlbumID))
			}),
		},
		{
			name:        "get_track",
			description: "One track: its Suno style prompt, its lyrics and the files that came back.",
			binding:     "GetTrack",
			schema:      object(map[string]any{"id": text("the track id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetTrack(in.ID))
			}),
		},
		{
			name: "list_suno_imports",
			description: "Songs imported from the producer's Suno library, newest first: Suno's title, " +
				"exact style prompt, lyrics, song id and URL, when it was made, whether its audio is here, " +
				"and the tracks made from it on albums. Importing itself is done in the window.",
			binding: "ListSunoImports",
			schema:  object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				return answer(app.ListSunoImports())
			}),
		},
		{
			name:        "get_suno_import",
			description: "One imported Suno song, with Suno's whole original answer in raw.",
			binding:     "GetSunoImport",
			schema:      object(map[string]any{"id": text("the import id (sunoimp_…)")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetSunoImport(in.ID))
			}),
		},
		{
			name: "assign_suno_import",
			description: "Put an imported Suno song on an album: makes a track there with Suno's title, " +
				"exact style prompt and lyrics, a provenance note, and the audio as its take when the " +
				"import has it. The import keeps its original either way. Assigning it to an album it " +
				"is on already changes nothing; to a second album it makes a second track. Spends nothing.",
			binding: "AssignSunoImport",
			schema: object(map[string]any{
				"importId": text("the import id"),
				"albumId":  text("the album to put it on"),
			}, "importId", "albumId"),
			run: with(func(app *App, in struct {
				ImportID string `json:"importId"`
				AlbumID  string `json:"albumId"`
			}) map[string]any {
				return answer(app.AssignSunoImport(in.ImportID, in.AlbumID))
			}),
		},
		{
			name: "organize_suno_imports",
			description: "Put many imported Suno songs on albums in one go, the way the window's review page does. " +
				"destinations are the places songs go, each with a key: an existing album (albumId), a new album " +
				"(albumName) under an existing artist (artistId) or a new one (artistName), or source:true for the " +
				"\"Imported from Suno\" holding album. A new artist or album whose name is taken is the existing " +
				"one, so a repeat makes no copies. assignments send each import to a destination key (empty leaves it " +
				"unassigned) with optional edits (title, prompt, lyrics) for its track; the import keeps Suno's " +
				"originals whatever the edits say. keepInSource also files every song under the holding album. " +
				"Checks the whole plan before writing; then each song is reported on its own. Spends nothing.",
			binding: "OrganizeSunoImports",
			schema: object(map[string]any{
				"destinations": array("where songs go", object(map[string]any{
					"key":           text("this plan's name for it, which assignments refer to"),
					"source":        boolean("the \"Imported from Suno\" holding album; the other fields are ignored"),
					"artistId":      text("an existing artist"),
					"artistName":    text("a new artist's name, when artistId is empty"),
					"albumId":       text("an existing album"),
					"albumName":     text("a new album's name, when albumId is empty"),
					"coverImportId": text("an import whose Suno cover a new album takes"),
				}, "key")),
				"assignments": array("one per import", object(map[string]any{
					"importId":    text("the import id"),
					"destination": text("a destination key; empty leaves it unassigned"),
					"edits": object(map[string]any{
						"title":  text("the track's name, when not Suno's"),
						"prompt": text("the track's style prompt, when not Suno's"),
						"lyrics": text("the track's lyrics, when not Suno's"),
					}),
				}, "importId")),
				"keepInSource": boolean("also keep every song under \"Imported from Suno\""),
			}, "assignments"),
			run: with(func(app *App, in SunoOrganizePlan) map[string]any {
				return answer(app.OrganizeSunoImports(in))
			}),
		},
		{
			name: "measure_suno_import",
			description: "Measure an imported Suno song's own audio with ffmpeg: tempo (with confidence and the other " +
				"octave), key and mode (with confidence), EBU R128 loudness, crest, spectral centroid, band balance, " +
				"stereo width and length. Answers why nothing was measured when the import has no audio here or " +
				"ffmpeg is missing — never an invented figure. Reuses an earlier measurement of the same file unless " +
				"force. Stored apart from the import, which is never changed. Spends nothing.",
			binding: "MeasureSunoImport",
			schema: object(map[string]any{
				"importId": text("the import id"),
				"force":    boolean("measure again even when this file was measured before"),
			}, "importId"),
			run: with(func(app *App, in struct {
				ImportID string `json:"importId"`
				Force    bool   `json:"force"`
			}) map[string]any {
				return answer(app.MeasureSunoImport(in.ImportID, in.Force))
			}),
		},
		{
			name:        "get_suno_import_measurements",
			description: "The stored audio measurements of these imports, without measuring anything.",
			binding:     "GetSunoImportMeasurements",
			schema:      object(map[string]any{"importIds": array("import ids", text("an import id"))}, "importIds"),
			run: with(func(app *App, in struct {
				ImportIDs []string `json:"importIds"`
			}) map[string]any {
				return answer(app.GetSunoImportMeasurements(in.ImportIDs))
			}),
		},
		{
			name: "build_sound_profile",
			description: "Derive an artist's base technical sound and each album's differences from imported Suno songs. " +
				"Measures each song's audio where it is here, reads the preserved style prompts, excluded styles and " +
				"lyrics, and stores a new DRAFT profile: the artist base (what the songs share), each album group's " +
				"departures from it, and the evidence for every line with the songs it cites (S1, S2…), measurements " +
				"kept apart from prompt-derived traits and from the model's interpretation. useModel asks the AI for the " +
				"style text; without it, or when no model answers, the text is written from the evidence and says so. " +
				"parentId reruns a profile as a new version (empty fields take the parent's) with an optional " +
				"refinement. Writes nothing to imports, tracks, artists or albums — apply_sound_profile does that.",
			binding: "BuildSoundProfile",
			schema: object(map[string]any{
				"name":       text("the profile's name"),
				"artistId":   text("the existing artist it is for"),
				"artistName": text("a new artist's name, when artistId is empty"),
				"songs": array("the chosen imports", object(map[string]any{
					"importId": text("the import id"),
					"group":    text("the album group key it belongs to; empty informs the base only"),
				}, "importId")),
				"groups": array("the album groups", object(map[string]any{
					"key":     text("this profile's name for it, which songs refer to"),
					"name":    text("the album's name"),
					"albumId": text("an existing album; empty makes one with this name when applied"),
				}, "key")),
				"refinement": text("the producer's direction for this version"),
				"parentId":   text("a profile to rerun as a new version"),
				"useModel":   boolean("ask the AI to write the style text"),
				"remeasure":  boolean("measure every song again rather than reuse earlier measurements"),
			}),
			run: with(func(app *App, in SoundProfileRequest) map[string]any {
				return answer(app.BuildSoundProfile(in))
			}),
		},
		{
			name:        "list_sound_profiles",
			description: "Every version of every sound profile, newest first, with its status (draft or applied).",
			binding:     "ListSoundProfiles",
			schema:      object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				return answer(app.ListSoundProfiles())
			}),
		},
		{
			name:        "get_sound_profile",
			description: "One sound profile version whole: songs, measurements, evidence with citations, generated text and the draft.",
			binding:     "GetSoundProfile",
			schema:      object(map[string]any{"id": text("the profile id (sprof_…)")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetSoundProfile(in.ID))
			}),
		},
		{
			name: "save_sound_profile_draft",
			description: "Store edits to a profile's draft text (the base style and album styles) and its name. " +
				"The generated text is kept beside the edits; nothing is applied.",
			binding: "SaveSoundProfileDraft",
			schema: object(map[string]any{
				"id":   text("the profile id"),
				"name": text("a new name; empty keeps it"),
				"draft": object(map[string]any{
					"baseStyle": text("the artist base style"),
					"albums": array("album styles", object(map[string]any{
						"key":   text("the album group key"),
						"style": text("the album's own style"),
					}, "key")),
				}),
			}, "id", "draft"),
			run: with(func(app *App, in struct {
				ID    string       `json:"id"`
				Name  string       `json:"name"`
				Draft ProfileDraft `json:"draft"`
			}) map[string]any {
				return answer(app.SaveSoundProfileDraft(in.ID, in.Name, in.Draft))
			}),
		},
		{
			name: "apply_sound_profile",
			description: "Write a profile's draft text to the artist's base style and each album's technical style, " +
				"making the artist or a named album when it does not exist. Remembers every style it replaced. " +
				"Imports and their tracks are untouched. Only when the producer has said to.",
			binding: "ApplySoundProfile",
			schema:  object(map[string]any{"id": text("the profile id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.ApplySoundProfile(in.ID))
			}),
		},
		{
			name:        "delete_sound_profile",
			description: "Delete one profile version. Other versions, the songs and anything it was applied to stay.",
			binding:     "DeleteSoundProfile",
			schema:      object(map[string]any{"id": text("the profile id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return done(app.DeleteSoundProfile(in.ID))
			}),
		},
		{
			name: "save_track",
			description: "Create or update a track. Omit id to create; a new track with no " +
				"position goes on the end. prompt is what gets pasted into Suno's Style " +
				"field and lyrics into its Lyrics field, so write both to Suno's shape — " +
				"see the track-generation skill.",
			binding: "SaveTrack",
			schema: object(map[string]any{
				"id":            text("the track id; omit to create"),
				"albumId":       text("the album this track belongs to"),
				"name":          text("the track title"),
				"position":      number("the running order, 1-based; omit to append"),
				"targetSeconds": number("the target length in seconds"),
				"prompt":        text("the Suno style prompt"),
				"lyrics":        text("the lyrics, with [Section] tags"),
				"notes":         text("anything else worth recording about this track"),
			}, "albumId", "name"),
			run: with(func(app *App, track Track) map[string]any {
				return answer(app.SaveTrack(track))
			}),
		},
		{
			name: "delete_track",
			description: "Delete a track and the rows naming its files. The audio stays on disk. " +
				"There is no undo.",
			binding: "DeleteTrack",
			schema:  object(map[string]any{"id": text("the track id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return done(app.DeleteTrack(in.ID))
			}),
		},
		{
			name: "reorder_tracks",
			description: "Write an album's running order as a whole: every track id, in the order " +
				"they should play. Returns the tracks in their new order.",
			binding: "ReorderTracks",
			schema: object(map[string]any{
				"albumId":  text("the album id"),
				"trackIds": array("every track on the album, in running order", text("a track id")),
			}, "albumId", "trackIds"),
			run: with(func(app *App, in struct {
				AlbumID  string   `json:"albumId"`
				TrackIDs []string `json:"trackIds"`
			}) map[string]any {
				return answer(app.ReorderTracks(in.AlbumID, in.TrackIDs))
			}),
		},
		{
			name: "playlist",
			description: "The play queue for one track, an album, an artist, a saved " +
				"playlist or the whole library, in playing order, with a loopback URL for each track's chosen take. " +
				"The URLs are served by the running app; a track with no takes is skipped.",
			binding: "Playlist",
			schema: object(map[string]any{
				"kind": oneOf("what to queue", "track", "album", "artist", "playlist", "all"),
				"id":   text("the track, album, artist or playlist id; omit for all"),
			}, "kind"),
			run: with(func(app *App, in struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
			}) map[string]any {
				return answer(app.Playlist(in.Kind, in.ID))
			}),
		},
		{
			name: "now_playing",
			description: "What the app's player is doing right now (#111): state (playing, paused or " +
				"stopped), the track title, artist and album, the position and length in seconds, and a " +
				"URL for the album's cover. Read from the running app; with the app closed, nothing is " +
				"playing. The same answer is served with no token at http://127.0.0.1:8799/now-playing.",
			binding: "NowPlaying",
			schema:  object(map[string]any{}),
			run: with(func(app *App, _ noArgs) map[string]any {
				// This server is its own process with no player, so it asks the
				// window's (see nowPlayingFromApp).
				return mcpResult(app.nowPlayingFromApp())
			}),
		},
		// Saved playlists (#107): named lists of tracks from any album, in the
		// rail under the artists.
		{
			name:        "list_playlists",
			description: "Every saved playlist by name, with how many tracks each holds.",
			binding:     "ListPlaylists",
			schema:      object(map[string]any{}),
			run: with(func(app *App, _ struct{}) map[string]any {
				return answer(app.ListPlaylists())
			}),
		},
		{
			name: "get_playlist",
			description: "One saved playlist with its entries in order: each track's name, " +
				"album and artist, and whether a take of it is on disk to play.",
			binding: "GetPlaylist",
			schema:  object(map[string]any{"id": text("the playlist id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return answer(app.GetPlaylist(in.ID))
			}),
		},
		{
			name: "save_playlist",
			description: "Create a playlist, or rename one. Omit id to create; a name is required. " +
				"Tracks are added and removed with add_to_playlist and remove_from_playlist; a whole " +
				"album or artist with add_collection_to_playlist or new_playlist_from_collection.",
			binding: "SavePlaylist",
			schema: object(map[string]any{
				"id":   text("the playlist id; omit to create"),
				"name": text("the playlist name"),
			}, "name"),
			run: with(func(app *App, p SavedPlaylist) map[string]any {
				return answer(app.SavePlaylist(p))
			}),
		},
		{
			name:        "delete_playlist",
			description: "Delete a playlist. Its tracks stay on their albums. There is no undo.",
			binding:     "DeletePlaylist",
			schema:      object(map[string]any{"id": text("the playlist id")}, "id"),
			run: with(func(app *App, in idArg) map[string]any {
				return done(app.DeletePlaylist(in.ID))
			}),
		},
		{
			name: "add_to_playlist",
			description: "Put a track at the end of a playlist. A track already in it stays " +
				"where it is. Returns the playlist.",
			binding: "AddToPlaylist",
			schema: object(map[string]any{
				"playlistId": text("the playlist id"),
				"trackId":    text("the track id"),
			}, "playlistId", "trackId"),
			run: with(func(app *App, in struct {
				PlaylistID string `json:"playlistId"`
				TrackID    string `json:"trackId"`
			}) map[string]any {
				return answer(app.AddToPlaylist(in.PlaylistID, in.TrackID))
			}),
		},
		{
			name: "add_collection_to_playlist",
			description: "Put every track of an album (in running order) or an artist (albums oldest " +
				"first) at the end of an existing playlist. Tracks already in it stay where they are. " +
				"Returns the playlist with how many were added and how many were already there; an " +
				"album or artist with no tracks is an error.",
			binding: "AddCollectionToPlaylist",
			schema: object(map[string]any{
				"playlistId": text("the playlist id"),
				"kind":       oneOf("what to add", "album", "artist"),
				"id":         text("the album or artist id"),
			}, "playlistId", "kind", "id"),
			run: with(func(app *App, in struct {
				PlaylistID string `json:"playlistId"`
				Kind       string `json:"kind"`
				ID         string `json:"id"`
			}) map[string]any {
				return answer(app.AddCollectionToPlaylist(in.PlaylistID, in.Kind, in.ID))
			}),
		},
		{
			name: "new_playlist_from_collection",
			description: "Make a new playlist holding every track of an album or an artist, in playing " +
				"order. Nothing is made when the album or artist has no tracks.",
			binding: "NewPlaylistFromCollection",
			schema: object(map[string]any{
				"name": text("the new playlist's name"),
				"kind": oneOf("what to add", "album", "artist"),
				"id":   text("the album or artist id"),
			}, "name", "kind", "id"),
			run: with(func(app *App, in struct {
				Name string `json:"name"`
				Kind string `json:"kind"`
				ID   string `json:"id"`
			}) map[string]any {
				return answer(app.NewPlaylistFromCollection(in.Name, in.Kind, in.ID))
			}),
		},
		{
			name: "remove_from_playlist",
			description: "Take one entry out of a playlist, by the entry id get_playlist reports " +
				"(not the track id). Returns the playlist.",
			binding: "RemoveFromPlaylist",
			schema: object(map[string]any{
				"playlistId": text("the playlist id"),
				"entryId":    text("the entry id, from get_playlist"),
			}, "playlistId", "entryId"),
			run: with(func(app *App, in struct {
				PlaylistID string `json:"playlistId"`
				EntryID    string `json:"entryId"`
			}) map[string]any {
				return answer(app.RemoveFromPlaylist(in.PlaylistID, in.EntryID))
			}),
		},
	}
}

// mcpToolDefinitions is what tools/list answers.
func mcpToolDefinitions() []map[string]any {
	tools := mcpTools()
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": t.schema,
		})
	}
	return out
}

// mcpToolCount is how many tools this server offers, for the Settings panel.
func mcpToolCount() int {
	return len(mcpTools())
}

// callMCPTool runs one by name.
func callMCPTool(app *App, name string, args json.RawMessage) map[string]any {
	// A call with no arguments object at all is legal, and every run below
	// unmarshals — so an empty body becomes an empty object rather than a decode
	// failure the model cannot act on.
	if len(strings.TrimSpace(string(args))) == 0 {
		args = json.RawMessage("{}")
	}
	for _, t := range mcpTools() {
		if t.name == name {
			return t.run(app, args)
		}
	}
	return mcpFailure(fmt.Errorf("no tool called %q", name))
}
