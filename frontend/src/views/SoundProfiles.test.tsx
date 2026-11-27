import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor, within} from '@testing-library/react'
import {app} from '../../wailsjs/go/models'

const bindings = vi.hoisted(() => ({
  ApplySoundProfile: vi.fn(),
  BuildSoundProfile: vi.fn(),
  DeleteSoundProfile: vi.fn(),
  GetAIReadiness: vi.fn(),
  GetSoundProfile: vi.fn(),
  GetSunoImportMeasurements: vi.fn(),
  ListSoundProfiles: vi.fn(),
  MeasureSunoImport: vi.fn(),
  SaveSoundProfileDraft: vi.fn(),
  LibraryTree: vi.fn(),
  GetMCPServer: vi.fn(),
  ListSunoImports: vi.fn(),
  OpenURL: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {LibraryProvider} from '../library/LibraryProvider'
import {SoundProfileList, SoundProfileReview, SoundProfileSetup} from './SoundProfiles'
import {SunoImports} from './SunoImports'

const tree = [
  {
    id: 'ar1',
    name: 'Lake House',
    albums: [
      {id: 'al1', name: 'Night Drives', trackCount: 2, updatedAt: '', artworkUrl: ''},
      {id: 'al2', name: 'Older', trackCount: 0, updatedAt: '', artworkUrl: ''},
    ],
  },
]

const imp = (id: string, title: string, albumId = '') =>
  app.SunoImport.createFrom({
    id,
    clipId: id + '-clip',
    source: 'suno',
    title,
    style: 'lofi, tape warmth, ' + title.toLowerCase(),
    negativeStyle: '',
    lyrics: '',
    seconds: 180,
    songUrl: 'https://suno.com/song/' + id,
    madeFrom: [],
    audioState: 'filed',
    importedAt: '2026-11-27T00:00:00Z',
    sourceCreatedAt: '2026-11-25T00:00:00Z',
    tracks: albumId
      ? [{trackId: 't-' + id, trackName: title, albumId, albumName: 'Night Drives', artistId: 'ar1', artistName: 'Lake House', at: ''}]
      : [],
  })

const measurement = (importId: string, state: string, extra: Partial<app.ImportMeasurement> = {}) =>
  app.ImportMeasurement.createFrom({importId, state, note: '', summary: '', audioPath: '', ...extra})

const profile = (extra: Record<string, unknown> = {}) =>
  app.SoundProfile.createFrom({
    id: 'sprof_1',
    rootId: 'sprof_1',
    parentId: '',
    version: 1,
    name: 'Lake House — sound profile',
    artistId: 'ar1',
    artistName: 'Lake House',
    groups: [{key: 'album-al1', name: 'Night Drives', albumId: 'al1'}],
    songs: [
      {
        key: 'S1',
        importId: 'i1',
        title: 'Night One',
        group: 'album-al1',
        style: 'lofi, tape warmth, night one',
        negativeStyle: '',
        seconds: 180,
        measurement: {state: 'measured', summary: '100.0 BPM · A minor', note: ''},
        observations: [{kind: 'measured', text: 'The prompt asks for 100 BPM; the audio measures 100.0', cites: ['S1']}],
      },
      {
        key: 'S2',
        importId: 'i2',
        title: 'No Audio',
        group: '',
        style: 'lofi, tape warmth',
        seconds: 200,
        measurement: {state: 'no_audio', summary: '', note: 'Suno wants a download credit for this song’s audio.'},
        observations: [],
      },
    ],
    base: {tracks: 2, measured: 1, cites: ['S1', 'S2']},
    baseEvidence: [
      {kind: 'measured', text: 'Tempo: median 100 BPM (measured from the audio, 1 of 2 songs)', cites: ['S1']},
      {kind: 'prompt', text: 'Style prompt phrase "lofi" in 2 of 2 songs', cites: ['S1', 'S2']},
    ],
    albums: [
      {
        key: 'album-al1',
        name: 'Night Drives',
        albumId: 'al1',
        set: {tracks: 1, measured: 1, cites: ['S1']},
        differences: [],
        distinct: [],
        dropped: [],
        evidence: [{kind: 'prompt', text: 'Style prompt phrase "night one" in 1 of 1 songs here', cites: ['S1']}],
      },
    ],
    fallbacks: ['[S2] No Audio: Suno wants a download credit for this song’s audio.'],
    writing: {
      source: 'model',
      service: 'Claude',
      fallback: '',
      baseStyle: 'lofi tape warmth, around 100 BPM',
      baseNotes: [{kind: 'interpretation', text: 'Warm, unhurried — every prompt says tape', cites: ['S1', 'S2']}],
      albums: [{key: 'album-al1', style: 'night drive, darker', notes: []}],
    },
    draft: {baseStyle: 'lofi tape warmth, around 100 BPM', albums: [{key: 'album-al1', style: 'night drive, darker'}]},
    status: 'draft',
    applied: null,
    createdAt: '2026-11-27T01:00:00Z',
    ...extra,
  })

beforeEach(() => {
  Object.values(bindings).forEach((b) => b.mockReset())
  bindings.LibraryTree.mockResolvedValue(tree)
  bindings.GetAIReadiness.mockResolvedValue({ready: true, why: '', name: 'Claude', service: 'claude'})
  bindings.GetSunoImportMeasurements.mockResolvedValue([])
  bindings.ListSoundProfiles.mockResolvedValue([
    {id: 'sprof_1', rootId: 'sprof_1', version: 1, name: 'Lake House — sound profile', status: 'draft'},
  ])
  bindings.GetSoundProfile.mockResolvedValue(profile())
})
afterEach(cleanup)

const wrap = (node: React.ReactNode) => render(<LibraryProvider>{node}</LibraryProvider>)

describe('SoundProfileSetup', () => {
  it('suggests the artist and album, measures each song, and builds the request', async () => {
    bindings.MeasureSunoImport.mockImplementation(async (id: string) =>
      id === 'i1'
        ? measurement('i1', 'measured', {summary: '100.0 BPM · A minor'})
        : measurement('i2', 'no_audio', {note: 'Imported without its audio, so nothing was measured.'}),
    )
    bindings.BuildSoundProfile.mockResolvedValue(profile())
    const onBuilt = vi.fn()
    wrap(<SoundProfileSetup imports={[imp('i1', 'Night One', 'al1'), imp('i2', 'No Audio')]} onBuilt={onBuilt} onCancel={vi.fn()} />)

    await waitFor(() => expect(screen.getByLabelText('Artist')).toHaveProperty('value', 'ar1'))
    expect(screen.getByLabelText('Album 1')).toHaveProperty('value', 'al1')
    expect(screen.getByLabelText('Album for Night One')).toHaveProperty('value', 'album-al1')
    expect(screen.getByLabelText('Album for No Audio')).toHaveProperty('value', '')
    expect(screen.getAllByText('Not measured yet')).toHaveLength(2)

    fireEvent.click(screen.getByRole('button', {name: /Measure audio/}))
    await screen.findByText('Measured')
    expect(screen.getByText('No audio here')).toBeTruthy()
    expect(screen.getByText('Imported without its audio, so nothing was measured.')).toBeTruthy()
    expect(screen.getByText(/1 of 2 measured/)).toBeTruthy()
    expect(bindings.MeasureSunoImport.mock.calls).toEqual([
      ['i1', false],
      ['i2', false],
    ])

    // Put the second song on a new album of its own.
    fireEvent.click(screen.getByRole('button', {name: /Add an album/}))
    fireEvent.change(screen.getByLabelText('New album name'), {target: {value: 'Credits Needed'}})
    fireEvent.change(screen.getByLabelText('Album for No Audio'), {target: {value: 'new-2'}})
    fireEvent.click(screen.getByRole('button', {name: 'Build the profile'}))

    await waitFor(() => expect(onBuilt).toHaveBeenCalledWith('sprof_1'))
    const req = bindings.BuildSoundProfile.mock.calls[0][0] as app.SoundProfileRequest
    expect(req.artistId).toBe('ar1')
    expect(req.useModel).toBe(true)
    expect(req.groups).toEqual([
      {key: 'album-al1', name: 'Night Drives', albumId: 'al1'},
      {key: 'new-2', name: 'Credits Needed', albumId: ''},
    ])
    expect(req.songs).toEqual([
      {importId: 'i1', group: 'album-al1'},
      {importId: 'i2', group: 'new-2'},
    ])
  })

  it('needs a name for a new artist, and writes without a model when none is connected', async () => {
    bindings.GetAIReadiness.mockResolvedValue({ready: false, why: 'No AI provider is connected.', name: ''})
    bindings.BuildSoundProfile.mockResolvedValue(profile())
    wrap(<SoundProfileSetup imports={[imp('i1', 'Loose One')]} onBuilt={vi.fn()} onCancel={vi.fn()} />)

    await screen.findByText('Choose the artist, or name a new one.')
    const box = screen.getByRole('checkbox', {name: /write the style text/})
    expect(box).toHaveProperty('disabled', true)
    expect(box).toHaveProperty('checked', false)
    expect(screen.getByText(/written from the measurements and prompts alone/)).toBeTruthy()
    expect(screen.getByRole('button', {name: 'Build the profile'})).toHaveProperty('disabled', true)

    fireEvent.change(screen.getByLabelText("New artist's name"), {target: {value: 'Fog'}})
    fireEvent.click(screen.getByRole('button', {name: 'Build the profile'}))
    await waitFor(() => expect(bindings.BuildSoundProfile).toHaveBeenCalled())
    const req = bindings.BuildSoundProfile.mock.calls[0][0] as app.SoundProfileRequest
    expect(req.artistName).toBe('Fog')
    expect(req.artistId).toBe('')
    expect(req.useModel).toBe(false)
    expect(req.groups).toEqual([])
  })

  it('shows a build failure and stays on the setup', async () => {
    bindings.BuildSoundProfile.mockRejectedValue(new Error('no imported Suno song sunoimp_x'))
    wrap(<SoundProfileSetup imports={[imp('i1', 'Night One', 'al1')]} onBuilt={vi.fn()} onCancel={vi.fn()} />)
    await waitFor(() => expect(screen.getByLabelText('Artist')).toHaveProperty('value', 'ar1'))
    fireEvent.click(screen.getByRole('button', {name: 'Build the profile'}))
    await screen.findByText('no imported Suno song sunoimp_x')
    expect(screen.getByRole('button', {name: 'Build the profile'})).toBeTruthy()
  })
})

describe('SoundProfileReview', () => {
  const handlers = {onOpen: vi.fn(), onClose: vi.fn(), onOpenArtist: vi.fn()}
  beforeEach(() => Object.values(handlers).forEach((h) => h.mockReset()))

  it('keeps measured, prompt and model lines apart, citing the songs', async () => {
    wrap(<SoundProfileReview profileId="sprof_1" {...handlers} />)
    await screen.findByLabelText('Artist base technical style')
    const why = screen.getByText('Why — the artist base').closest('details')!
    const measured = why.querySelector('[data-kind="measured"]')!
    const prompt = why.querySelector('[data-kind="prompt"]')!
    const model = why.querySelector('[data-kind="interpretation"]')!
    expect(within(measured as HTMLElement).getByText('Measured from the audio')).toBeTruthy()
    expect(measured.textContent).toContain('Tempo: median 100 BPM')
    expect(prompt.textContent).toContain('"lofi" in 2 of 2 songs')
    expect(model.textContent).toContain("The model's interpretation")
    expect(model.textContent).toContain('every prompt says tape')
    // Citations link to the songs, titled with them.
    const chip = within(model as HTMLElement).getByText('S2')
    expect(chip.getAttribute('href')).toBe('#song-S2')
    expect(chip.getAttribute('title')).toBe('No Audio')
    // What could not be heard is said, not hidden.
    expect(screen.getByText('What could not be heard')).toBeTruthy()
    expect(screen.getByText(/text written by Claude/)).toBeTruthy()
  })

  it('edits the draft beside the generated text, saves, then applies', async () => {
    bindings.SaveSoundProfileDraft.mockImplementation(async (_id: string, name: string, draft: app.ProfileDraft) =>
      profile({name, draft}),
    )
    bindings.ApplySoundProfile.mockResolvedValue(
      profile({
        status: 'applied',
        applied: {
          at: '2026-11-27T02:00:00Z',
          artistId: 'ar1',
          artistName: 'Lake House',
          newArtist: false,
          previousBaseStyle: 'the old base',
          albums: [{key: 'album-al1', albumId: 'al1', albumName: 'Night Drives', newAlbum: false, previousStyle: 'old'}],
        },
      }),
    )
    wrap(<SoundProfileReview profileId="sprof_1" {...handlers} />)
    const base = await screen.findByLabelText('Artist base technical style')
    expect(screen.getByRole('button', {name: 'Saved'})).toHaveProperty('disabled', true)

    fireEvent.change(base, {target: {value: 'lofi tape warmth, edited'}})
    expect(screen.getByText('Edited — the generated text is kept.')).toBeTruthy()
    // Applying or rerunning waits for the edits to be saved.
    expect(screen.getByRole('button', {name: /Apply to the artist/})).toHaveProperty('disabled', true)
    expect(screen.getByRole('button', {name: /Rerun or refine/})).toHaveProperty('disabled', true)

    fireEvent.click(screen.getByRole('button', {name: 'Save edits'}))
    await screen.findByRole('button', {name: 'Saved'})
    const [id, , draft] = bindings.SaveSoundProfileDraft.mock.calls[0]
    expect(id).toBe('sprof_1')
    expect(draft.baseStyle).toBe('lofi tape warmth, edited')
    expect(draft.albums).toEqual([{key: 'album-al1', style: 'night drive, darker'}])

    fireEvent.click(screen.getByRole('button', {name: /Apply to the artist/}))
    const dialog = screen.getByRole('dialog', {name: 'Apply this profile?'})
    expect(within(dialog).getByText(/Night Drives: its technical style is replaced/)).toBeTruthy()
    expect(within(dialog).getByText(/Suno prompts and the tracks made from them are not changed/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole('button', {name: 'Apply'}))
    await screen.findByText(/Applied .* to/)
    expect(bindings.ApplySoundProfile).toHaveBeenCalledWith('sprof_1')
    expect(screen.getByText('The base style it replaced')).toBeTruthy()
  })

  it('reruns as a new version with a direction, leaving this one', async () => {
    bindings.BuildSoundProfile.mockResolvedValue(profile({id: 'sprof_2', version: 2, parentId: 'sprof_1'}))
    wrap(<SoundProfileReview profileId="sprof_1" {...handlers} />)
    await screen.findByLabelText('Artist base technical style')
    fireEvent.click(screen.getByRole('button', {name: /Rerun or refine/}))
    const dialog = screen.getByRole('dialog', {name: 'Rerun or refine'})
    fireEvent.change(within(dialog).getByLabelText(/Direction for the new version/), {target: {value: 'more vocal detail'}})
    fireEvent.click(within(dialog).getByRole('checkbox', {name: /Measure every song/}))
    fireEvent.click(within(dialog).getByRole('button', {name: 'Make version 2'}))
    await waitFor(() => expect(handlers.onOpen).toHaveBeenCalledWith('sprof_2'))
    const req = bindings.BuildSoundProfile.mock.calls[0][0] as app.SoundProfileRequest
    expect(req.parentId).toBe('sprof_1')
    expect(req.refinement).toBe('more vocal detail')
    expect(req.remeasure).toBe(true)
    expect(req.songs).toEqual([])
    expect(req.groups).toBeNull()
  })

  it('says when the text was written without a model, and asks before discarding edits', async () => {
    bindings.GetSoundProfile.mockResolvedValue(
      profile({
        writing: {
          source: 'evidence',
          service: '',
          fallback: 'The model could not be asked (no AI provider is connected), so this was written from the evidence alone.',
          baseStyle: 'lofi, tape warmth',
          baseNotes: [],
          albums: [{key: 'album-al1', style: 'night one', notes: []}],
        },
        draft: {baseStyle: 'lofi, tape warmth', albums: [{key: 'album-al1', style: 'night one'}]},
      }),
    )
    wrap(<SoundProfileReview profileId="sprof_1" {...handlers} />)
    await screen.findByText(/so this was written from the evidence alone/)
    expect(screen.getByText(/text written from the evidence, without a model/)).toBeTruthy()
    expect(screen.queryByText("The model's interpretation")).toBeNull()

    fireEvent.change(screen.getByLabelText('Night Drives — the album\'s own style'), {target: {value: 'changed'}})
    fireEvent.click(screen.getByRole('button', {name: 'Back to profiles'}))
    const dialog = screen.getByRole('dialog', {name: 'Discard your edits?'})
    expect(handlers.onClose).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', {name: 'Discard'}))
    expect(handlers.onClose).toHaveBeenCalled()
  })
})

describe('Sound profiles in the imports page', () => {
  it('builds a profile from the ticked imported songs, and lists profiles', async () => {
    bindings.GetMCPServer.mockResolvedValue({state: 'connected'})
    bindings.ListSunoImports.mockResolvedValue([imp('i1', 'Night One', 'al1'), imp('i2', 'No Audio')])
    wrap(<SunoImports initialTab="imported" onOpenAlbum={vi.fn()} onOpenArtist={vi.fn()} />)

    const build = await screen.findByRole('button', {name: 'Build sound profile'})
    expect(build).toHaveProperty('disabled', true)
    fireEvent.click(screen.getByLabelText('Select Night One'))
    fireEvent.click(screen.getByLabelText('Select No Audio'))
    fireEvent.click(screen.getByRole('button', {name: 'Build sound profile from 2'}))
    await screen.findByText('Build a sound profile')
    await waitFor(() => expect(screen.getByLabelText('Artist')).toHaveProperty('value', 'ar1'))

    fireEvent.click(screen.getByRole('button', {name: 'Cancel'}))
    fireEvent.click(screen.getByRole('tab', {name: 'Sound profiles'}))
    fireEvent.click(await screen.findByText('Lake House — sound profile'))
    await screen.findByLabelText('Artist base technical style')
    expect(bindings.GetSoundProfile).toHaveBeenCalledWith('sprof_1')
  })

  it('has an empty state for no profiles', async () => {
    bindings.ListSoundProfiles.mockResolvedValue([])
    wrap(<SoundProfileList onOpen={vi.fn()} />)
    await screen.findByText('No sound profiles yet')
  })
})
