import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor, within} from '@testing-library/react'
import {app} from '../../wailsjs/go/models'

const bindings = vi.hoisted(() => ({
  OrganizeSunoImports: vi.fn(),
  LibraryTree: vi.fn(),
  OpenURL: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {LibraryProvider} from '../library/LibraryProvider'
import {SunoOrganizer} from './SunoOrganizer'

const imp = (id: string, title: string, extra: Partial<app.SunoImport> = {}) =>
  app.SunoImport.createFrom({
    id,
    clipId: id + '-0000-0000',
    source: 'suno',
    title,
    style: 'style of ' + title,
    negativeStyle: '',
    lyrics: 'words of ' + title,
    model: 'v5',
    kind: 'generate',
    seconds: 120,
    songUrl: 'https://suno.com/song/' + id,
    coverUrl: '',
    coverFile: id + '.jpg',
    artworkUrl: '',
    madeFrom: [],
    sourceCreatedAt: '2026-11-25T00:00:00Z',
    audioState: 'none',
    tracks: [],
    ...extra,
  })

const tree = [
  {
    id: 'ar1',
    name: 'Lake House',
    albums: [{id: 'al1', name: 'Back Catalogue', trackCount: 1, updatedAt: '', artworkUrl: ''}],
  },
]

const report = (items: Partial<app.SunoOrganizeItem>[], albums: Partial<app.SunoOrganizedAlbum>[] = []) => {
  const n = (o: string) => items.filter((it) => it.outcome === o).length
  return app.SunoOrganizeReport.createFrom({
    items,
    albums,
    added: n('added'),
    already: n('already'),
    left: n('left'),
    failed: n('failed'),
  })
}

const handlers = {onClose: vi.fn(), onOpenAlbum: vi.fn(), onOpenArtist: vi.fn()}

async function show(imports: app.SunoImport[], from?: string) {
  render(
    <LibraryProvider>
      <SunoOrganizer imports={imports} from={from} {...handlers} />
    </LibraryProvider>,
  )
  // The library tree arrives after the first render.
  await waitFor(() => expect(bindings.LibraryTree).toHaveBeenCalled())
}

const plan = () => bindings.OrganizeSunoImports.mock.calls[0][0] as app.SunoOrganizePlan

beforeEach(() => {
  bindings.LibraryTree.mockResolvedValue(tree)
  bindings.OrganizeSunoImports.mockReset()
  Object.values(handlers).forEach((h) => h.mockReset())
})
afterEach(cleanup)

describe('SunoOrganizer', () => {
  it('imports into a new album named in the dialog, suggesting the Suno collection', async () => {
    bindings.OrganizeSunoImports.mockResolvedValue(
      report(
        [
          {importId: 'a', title: 'One', outcome: 'added', albumName: 'Deep Vibes', artistName: 'Steam Club'},
          {importId: 'b', title: 'Two', outcome: 'added', albumName: 'Deep Vibes', artistName: 'Steam Club'},
        ],
        [{key: 'd1', albumId: 'new-al', artistId: 'new-ar', albumName: 'Deep Vibes', artistName: 'Steam Club', newAlbum: true, newArtist: true, added: 2}],
      ),
    )
    await show([imp('a', 'One'), imp('b', 'Two')], 'Deep Vibes')

    // The album name is suggested; the artist must be given.
    expect(screen.getByLabelText("New album's name")).toHaveProperty('value', 'Deep Vibes')
    expect(screen.getByText('Choose or name the artist for each new album.')).toBeTruthy()
    expect(screen.getByRole('button', {name: /Assign…/})).toHaveProperty('disabled', true)
    fireEvent.change(screen.getByLabelText("New artist's name"), {target: {value: 'Steam Club'}})

    fireEvent.click(screen.getByRole('button', {name: /Assign…/}))
    const dialog = screen.getByRole('dialog', {name: 'Name the new albums'})
    expect(within(dialog).getByText(/Suno keeps songs in workspaces and playlists, not albums/)).toBeTruthy()
    expect(within(dialog).getByText(/“Deep Vibes”/)).toBeTruthy()
    // Renamed in the dialog itself.
    fireEvent.change(within(dialog).getByLabelText(/New album/), {target: {value: 'Deep Vibes Vol 1'}})
    fireEvent.click(within(dialog).getByRole('button', {name: 'Assign 2 songs'}))

    await screen.findByLabelText('Assignment result')
    expect(plan().destinations).toEqual([
      expect.objectContaining({key: 'd1', artistName: 'Steam Club', albumName: 'Deep Vibes Vol 1', coverImportId: 'a'}),
    ])
    expect(plan().assignments.map((a) => [a.importId, a.destination])).toEqual([
      ['a', 'd1'],
      ['b', 'd1'],
    ])
    expect(screen.getByText('2 added · 0 already there')).toBeTruthy()
    // A made artist has had no interview; the result offers the way to it.
    fireEvent.click(screen.getByRole('button', {name: 'Open the artist'}))
    expect(handlers.onOpenArtist).toHaveBeenCalledWith('new-ar')
    fireEvent.click(screen.getByRole('button', {name: 'Open album'}))
    expect(handlers.onOpenAlbum).toHaveBeenCalledWith('new-al', 'new-ar')
  })

  it('splits songs between an existing album and the holding artist, and leaves one', async () => {
    bindings.OrganizeSunoImports.mockResolvedValue(report([{importId: 'a', outcome: 'added'}]))
    await show([imp('a', 'One'), imp('b', 'Two'), imp('c', 'Three')])

    // Destination 1 becomes the existing album.
    const first = screen.getByLabelText('Destination 1')
    fireEvent.change(within(first).getByLabelText('Put them on'), {target: {value: 'existing'}})
    await waitFor(() => expect(within(first).getAllByRole('option').length).toBeGreaterThan(1))
    fireEvent.change(within(first).getByLabelText('Album'), {target: {value: 'al1'}})

    // A holding destination for "Two", by bulk selection.
    fireEvent.click(screen.getByRole('button', {name: /to sort later/}))
    fireEvent.click(screen.getByLabelText('Select Two'))
    fireEvent.click(screen.getByRole('button', {name: /Imported from Suno — Suno library \(sort later\)/}))
    // "Three" not now, from its own row.
    fireEvent.change(screen.getByLabelText('Destination for Three'), {target: {value: ''}})

    expect(screen.getByText('1 → Lake House — Back Catalogue')).toBeTruthy()
    expect(screen.getByText('1 → Imported from Suno — Suno library (sort later)')).toBeTruthy()
    expect(screen.getByText('1 left unassigned')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', {name: /Assign…/}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Assign 2 songs'}))
    await screen.findByLabelText('Assignment result')
    expect(plan().destinations).toEqual([
      expect.objectContaining({key: 'd1', albumId: 'al1'}),
      expect.objectContaining({key: 'd2', source: true}),
    ])
    expect(plan().assignments.map((a) => a.destination)).toEqual(['d1', 'd2', ''])
    expect(plan().keepInSource).toBe(false)
  })

  it('previews Suno’s original and edits only the track', async () => {
    bindings.OrganizeSunoImports.mockResolvedValue(report([{importId: 'a', outcome: 'added'}]))
    await show([imp('a', 'Sauna Smok', {negativeStyle: 'no trap hats'})])
    fireEvent.change(screen.getByLabelText("New artist's name"), {target: {value: 'Steam Club'}})

    fireEvent.click(screen.getByRole('button', {name: 'Preview Sauna Smok'}))
    expect(screen.getByText('style of Sauna Smok', {selector: 'pre'})).toBeTruthy()
    expect(screen.getByText('no trap hats')).toBeTruthy()
    expect(screen.getByText('https://suno.com/song/a')).toBeTruthy()

    fireEvent.change(screen.getByLabelText('Track title for Sauna Smok'), {target: {value: 'Sauna Smoke'}})
    fireEvent.change(screen.getByLabelText('Lyrics'), {target: {value: 'new words'}})
    expect(screen.getByText('Edited')).toBeTruthy()
    // Suno's original is still what is shown as the original.
    expect(screen.getByText('words of Sauna Smok', {selector: 'pre'})).toBeTruthy()

    // Reset, then edit just the title, and assign.
    fireEvent.click(screen.getByRole('button', {name: /Reset to Suno/}))
    expect(screen.queryByText('Edited')).toBeNull()
    fireEvent.change(screen.getByLabelText('Track title for Sauna Smok'), {target: {value: 'Sauna Smoke'}})
    fireEvent.click(screen.getByLabelText(/Also keep every song under/))
    fireEvent.click(screen.getByRole('button', {name: /Assign…/}))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText(/All of them also kept under Imported from Suno/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole('button', {name: 'Assign 1 song'}))
    await screen.findByLabelText('Assignment result')
    expect(plan().assignments[0].edits).toEqual({title: 'Sauna Smoke'})
    expect(plan().keepInSource).toBe(true)
  })

  it('cancels without writing, asking first once something was changed', async () => {
    await show([imp('a', 'One')])
    fireEvent.click(screen.getByRole('button', {name: 'Cancel'}))
    expect(handlers.onClose).toHaveBeenCalledTimes(1)

    fireEvent.change(screen.getByLabelText("New artist's name"), {target: {value: 'X'}})
    fireEvent.click(screen.getByRole('button', {name: 'Cancel'}))
    const confirm = screen.getByRole('dialog', {name: 'Discard these choices?'})
    fireEvent.click(within(confirm).getByRole('button', {name: 'Keep reviewing'}))
    expect(handlers.onClose).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', {name: 'Cancel'}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Discard'}))
    expect(handlers.onClose).toHaveBeenCalledTimes(2)
    expect(bindings.OrganizeSunoImports).not.toHaveBeenCalled()
  })

  it('reports a partial result and retries only the failed songs', async () => {
    bindings.OrganizeSunoImports.mockResolvedValueOnce(
      report([
        {importId: 'a', title: 'One', outcome: 'added'},
        {importId: 'b', title: 'Two', outcome: 'failed', message: 'disk full'},
        {importId: 'c', title: 'Three', outcome: 'already', message: 'Already on Back Catalogue — nothing was changed.'},
      ]),
    )
    bindings.OrganizeSunoImports.mockResolvedValueOnce(report([{importId: 'b', title: 'Two', outcome: 'added'}]))
    await show([imp('a', 'One'), imp('b', 'Two'), imp('c', 'Three', {tracks: [app.SunoImportTrack.createFrom({albumId: 'al1'})]})])

    const first = screen.getByLabelText('Destination 1')
    fireEvent.change(within(first).getByLabelText('Put them on'), {target: {value: 'existing'}})
    await waitFor(() => expect(within(first).getAllByRole('option').length).toBeGreaterThan(1))
    fireEvent.change(within(first).getByLabelText('Album'), {target: {value: 'al1'}})
    // The duplicate is called out before anything is sent.
    expect(screen.getByText('1 song is on the chosen album already and will be skipped, not added twice.')).toBeTruthy()
    expect(screen.getByText('Already there')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', {name: /Assign…/}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Assign 3 songs'}))
    await screen.findByLabelText('Assignment result')
    expect(screen.getByText('Assigned, with some songs left over')).toBeTruthy()
    expect(screen.getByText('disk full')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', {name: 'Retry 1 failed'}))
    await waitFor(() => expect(bindings.OrganizeSunoImports).toHaveBeenCalledTimes(2))
    const retry = bindings.OrganizeSunoImports.mock.calls[1][0] as app.SunoOrganizePlan
    expect(retry.assignments.map((a) => a.importId)).toEqual(['b'])
    await screen.findByText('Assigned')
    expect(screen.queryByRole('button', {name: /Retry/})).toBeNull()
  })

  it('says a refused plan and keeps the draft', async () => {
    bindings.OrganizeSunoImports.mockRejectedValue(new Error('the album chosen for "d1" is gone'))
    await show([imp('a', 'One')])
    fireEvent.change(screen.getByLabelText("New artist's name"), {target: {value: 'X'}})
    fireEvent.click(screen.getByRole('button', {name: /Assign…/}))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', {name: 'Assign 1 song'}))
    expect(await within(screen.getByRole('dialog')).findByText(/is gone/)).toBeTruthy()
    expect(screen.queryByLabelText('Assignment result')).toBeNull()
  })

  it('has an empty state', async () => {
    await show([])
    expect(screen.getByText('No songs to organize')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', {name: 'Back'}))
    expect(handlers.onClose).toHaveBeenCalled()
  })

  it('stays quick with a large selection: one destination, bulk send', async () => {
    bindings.OrganizeSunoImports.mockResolvedValue(report([]))
    const many = Array.from({length: 200}, (_, i) => imp('s' + i, 'Song ' + i))
    await show(many)
    fireEvent.change(screen.getByLabelText('Filter'), {target: {value: 'Song 19'}})
    // Song 19 and Song 190–199.
    expect(screen.getAllByLabelText(/^Select Song/)).toHaveLength(11)
    fireEvent.click(screen.getByLabelText('Select all shown'))
    fireEvent.click(screen.getByRole('button', {name: 'Not now'}))
    expect(screen.getByText('189 → New artist — From Suno, ' + new Date().toLocaleDateString(undefined, {day: 'numeric', month: 'short', year: 'numeric'}) + ' (new)')).toBeTruthy()
    expect(screen.getByText('11 left unassigned')).toBeTruthy()
  })
})
