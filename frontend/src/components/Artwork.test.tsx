import {afterEach, describe, expect, it} from 'vitest'
import {cleanup, fireEvent, render, screen} from '@testing-library/react'
import {CoverArt, CoverMosaic, artistCovers} from './Artwork'
import {app} from '../../wailsjs/go/models'

afterEach(cleanup)

describe('CoverArt', () => {
  it('draws the real cover when there is one', () => {
    render(<CoverArt url="http://127.0.0.1/artwork/night.png" name="Night Drive" />)
    const img = screen.getByRole('img', {name: 'Cover of Night Drive'})
    expect(img.tagName).toBe('IMG')
    expect(img.getAttribute('src')).toBe('http://127.0.0.1/artwork/night.png')
  })

  it('draws the lettered tile, not a disc, when there is none', () => {
    const {container} = render(<CoverArt url="" name="Night Drive" />)
    const tile = screen.getByRole('img', {name: /Night Drive — no artwork yet/})
    expect(tile.tagName).toBe('SPAN')
    expect(tile.textContent).toBe('ND')
    expect(container.querySelector('img')).toBeNull()
  })

  it('falls back when the cover fails to load', () => {
    render(<CoverArt url="http://127.0.0.1/artwork/gone.png" name="Gone" />)
    fireEvent.error(screen.getByRole('img', {name: 'Cover of Gone'}))
    expect(screen.getByRole('img', {name: /Gone — no artwork yet/})).toBeTruthy()
  })
})

describe('CoverMosaic', () => {
  it('tiles up to four distinct covers', () => {
    const {container} = render(
      <CoverMosaic urls={['a.png', 'b.png', 'a.png', 'c.png', 'd.png', 'e.png']} name="Mix" />,
    )
    const mosaic = screen.getByRole('img', {name: 'Covers from Mix'})
    expect(mosaic.getAttribute('data-artwork')).toBe('mosaic')
    const srcs = [...container.querySelectorAll('img')].map((img) => img.getAttribute('src'))
    expect(srcs).toEqual(['a.png', 'b.png', 'c.png', 'd.png'])
  })

  it('drops a cover that fails to load, down to the fallback', () => {
    const {container} = render(<CoverMosaic urls={['a.png', 'b.png']} name="Mix" />)
    fireEvent.error(container.querySelectorAll('img')[1])
    // One left: a single cover, no broken corner.
    expect(screen.getByRole('img', {name: 'Cover of Mix'}).getAttribute('src')).toBe('a.png')
    fireEvent.error(screen.getByRole('img', {name: 'Cover of Mix'}))
    expect(screen.getByRole('img', {name: /Mix — no artwork yet/})).toBeTruthy()
  })

  it('is a single cover with one, and the fallback with none', () => {
    render(<CoverMosaic urls={['only.png']} name="One" />)
    expect(screen.getByRole('img', {name: 'Cover of One'})).toBeTruthy()
    cleanup()
    render(<CoverMosaic urls={[]} name="None" fallback={<i>list</i>} />)
    expect(screen.getByRole('img', {name: /None — no artwork yet/}).textContent).toBe('list')
  })
})

describe('artistCovers', () => {
  it('lists an artist’s covers newest record first, skipping albums with none', () => {
    const artist = app.LibraryArtist.createFrom({
      id: 'ar',
      name: 'Ar',
      albums: [
        {id: '1', name: 'Old', trackCount: 0, updatedAt: '2026-01-01', artworkUrl: 'old.png'},
        {id: '2', name: 'Bare', trackCount: 0, updatedAt: '2026-06-01', artworkUrl: ''},
        {id: '3', name: 'New', trackCount: 0, updatedAt: '2026-05-01', artworkUrl: 'new.png'},
      ],
    })
    expect(artistCovers(artist)).toEqual(['new.png', 'old.png'])
  })
})
