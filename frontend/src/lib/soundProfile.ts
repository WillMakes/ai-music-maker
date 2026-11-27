import {app} from '../../wailsjs/go/models'

/**
 * The sound-profile setup's rules (BuildSoundProfile, soundprofile.go), kept
 * out of the component so they are plain functions with tests: which artist
 * and albums a selection suggests, what request a setup becomes, and whether
 * the draft on screen differs from the one stored.
 */

export interface GroupDraft {
  key: string
  name: string
  /** An existing album, or '' for one applying will make. */
  albumId: string
}

export interface SetupDraft {
  name: string
  /** An existing artist, or '' for a new one called artistName. */
  artistId: string
  artistName: string
  groups: GroupDraft[]
  /** Import id → group key ('' informs the base only). */
  songs: {importId: string; group: string}[]
  useModel: boolean
}

interface TreeArtist {
  id: string
  name: string
  albums: {id: string; name: string}[]
}

/**
 * Where a selection already sits suggests the profile: the artist most of
 * its songs are on, and one album group per album of that artist they are
 * on. A song on none of them informs the base only until it is put in one.
 */
export function suggestSetup(imports: app.SunoImport[], tree: TreeArtist[], useModel: boolean): SetupDraft {
  const votes = new Map<string, number>()
  for (const imp of imports) {
    for (const artistId of new Set(imp.tracks.map((t) => t.artistId))) {
      votes.set(artistId, (votes.get(artistId) ?? 0) + 1)
    }
  }
  let artistId = ''
  let best = 0
  for (const [id, n] of votes) {
    if (n > best && tree.some((a) => a.id === id)) {
      artistId = id
      best = n
    }
  }
  const artist = tree.find((a) => a.id === artistId)
  const groups: GroupDraft[] = []
  const songs = imports.map((imp) => {
    const on = imp.tracks.find((t) => t.artistId === artistId && artist?.albums.some((al) => al.id === t.albumId))
    if (!on) return {importId: imp.id, group: ''}
    const key = 'album-' + on.albumId
    if (!groups.some((g) => g.key === key)) groups.push({key, name: on.albumName, albumId: on.albumId})
    return {importId: imp.id, group: key}
  })
  return {
    name: artist ? `${artist.name} — sound profile` : '',
    artistId,
    artistName: '',
    groups,
    songs,
    useModel,
  }
}

/** A fresh key for a new album group. */
export function nextGroupKey(groups: GroupDraft[]): string {
  let n = groups.length + 1
  while (groups.some((g) => g.key === `new-${n}`)) n++
  return `new-${n}`
}

/** What is wrong with a setup before it can be built, or '' when nothing. */
export function setupProblem(s: SetupDraft): string {
  if (s.songs.length === 0) return 'Choose at least one imported song.'
  if (!s.artistId && !s.artistName.trim()) return 'Choose the artist, or name a new one.'
  const used = new Set(s.songs.map((song) => song.group).filter(Boolean))
  for (const g of s.groups) {
    if (used.has(g.key) && !g.albumId && !g.name.trim()) return 'Every album with songs needs a name.'
  }
  return ''
}

/**
 * The request a setup becomes. Albums no song is in are left out: an album
 * profile is the difference its own songs make, and with none there is none.
 */
export function buildRequest(s: SetupDraft): app.SoundProfileRequest {
  const used = new Set(s.songs.map((song) => song.group).filter(Boolean))
  return app.SoundProfileRequest.createFrom({
    name: s.name.trim(),
    artistId: s.artistId,
    artistName: s.artistId ? '' : s.artistName.trim(),
    songs: s.songs.map((song) => ({importId: song.importId, group: song.group})),
    groups: s.groups
      .filter((g) => used.has(g.key))
      .map((g) => ({key: g.key, name: g.name.trim(), albumId: g.albumId})),
    refinement: '',
    parentId: '',
    useModel: s.useModel,
    remeasure: false,
  })
}

export interface DraftText {
  baseStyle: string
  albums: Record<string, string>
}

export function draftText(d: app.ProfileDraft): DraftText {
  const albums: Record<string, string> = {}
  for (const al of d.albums ?? []) albums[al.key] = al.style
  return {baseStyle: d.baseStyle, albums}
}

export function writingText(w: app.ProfileWriting): DraftText {
  const albums: Record<string, string> = {}
  for (const al of w.albums ?? []) albums[al.key] = al.style
  return {baseStyle: w.baseStyle, albums}
}

export function sameText(a: DraftText, b: DraftText): boolean {
  if (a.baseStyle !== b.baseStyle) return false
  const keys = new Set([...Object.keys(a.albums), ...Object.keys(b.albums)])
  for (const k of keys) if ((a.albums[k] ?? '') !== (b.albums[k] ?? '')) return false
  return true
}

export function toDraft(t: DraftText, profile: app.SoundProfile): app.ProfileDraft {
  return app.ProfileDraft.createFrom({
    baseStyle: t.baseStyle,
    albums: profile.albums.map((al) => ({key: al.key, style: t.albums[al.key] ?? ''})),
    editedAt: '',
  })
}

/** Every version of the profile this one belongs to, oldest first. */
export function versionsOf(all: app.SoundProfileSummary[], rootId: string): app.SoundProfileSummary[] {
  return all.filter((p) => p.rootId === rootId).sort((a, b) => a.version - b.version)
}

/** The latest version of each profile, newest first, for the list. */
export function latestVersions(all: app.SoundProfileSummary[]): app.SoundProfileSummary[] {
  const latest = new Map<string, app.SoundProfileSummary>()
  for (const p of all) {
    const seen = latest.get(p.rootId)
    if (!seen || p.version > seen.version) latest.set(p.rootId, p)
  }
  return [...latest.values()].sort((a, b) => (a.createdAt < b.createdAt ? 1 : -1))
}

export const KIND_LABEL: Record<string, string> = {
  measured: 'Measured from the audio',
  prompt: "From Suno's prompts and lyrics",
  interpretation: "The model's interpretation",
}

/** Observations split by kind, in the order the page shows them. */
export function byKind(obs: app.Observation[]): {kind: string; items: app.Observation[]}[] {
  return ['measured', 'prompt', 'interpretation']
    .map((kind) => ({kind, items: obs.filter((o) => o.kind === kind)}))
    .filter((g) => g.items.length > 0)
}

export const MEASURE_LABEL: Record<string, {label: string; tone: 'ok' | 'warn' | 'danger' | 'muted'}> = {
  measured: {label: 'Measured', tone: 'ok'},
  no_audio: {label: 'No audio here', tone: 'muted'},
  missing_file: {label: 'Audio file missing', tone: 'warn'},
  no_tool: {label: 'ffmpeg not installed', tone: 'warn'},
  failed: {label: 'Could not measure', tone: 'danger'},
}
