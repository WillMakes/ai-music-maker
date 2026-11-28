import {useState, type ReactNode} from 'react'
import {clsx} from 'clsx'
import {app} from '../../wailsjs/go/models'
import {initials} from '../lib/recent'

/**
 * Artwork that fills its box: the real cover where there is one, and a quiet
 * lettered tile where there is not.
 *
 * Fluid rather than sized in pixels (Cover in ArtistDetails is the fixed-size
 * list version), because the dashboard's cards are laid out by the grid and the
 * picture should take whatever square the card gives it.
 *
 * The fallback is typography on the tile token, not a stock disc: a wall of
 * identical disc icons was what made Home read as placeholder. Initials keep
 * records distinguishable at a glance without inventing a picture for them. A
 * cover that fails to load (a file moved, a bridge token rotated) drops to the
 * same tile rather than a broken-image glyph.
 */
export function CoverArt({
  url,
  name,
  className,
  fallback,
}: {
  url: string
  name: string
  className?: string
  /** What the tile shows instead of initials (a playlist's list icon). */
  fallback?: ReactNode
}) {
  const [broken, setBroken] = useState(false)
  if (url && !broken) {
    return (
      <img
        className={clsx('aspect-square w-full object-cover', className)}
        src={url}
        alt={'Cover of ' + name}
        loading="lazy"
        onError={() => setBroken(true)}
      />
    )
  }
  return <ArtFallback name={name} className={className} icon={fallback} />
}

/** The no-artwork tile: the record's initials, or an icon, on the tile token. */
export function ArtFallback({
  name,
  className,
  icon,
}: {
  name: string
  className?: string
  icon?: ReactNode
}) {
  return (
    <span
      className={clsx(
        'flex aspect-square w-full select-none items-center justify-center bg-tile text-fg-muted [container-type:inline-size]',
        className,
      )}
      role="img"
      aria-label={name + ' — no artwork yet'}
      data-artwork="fallback"
    >
      {icon ?? (
        <span className="text-[clamp(0.65rem,30cqw,2.5rem)] font-semibold tracking-wide opacity-80">
          {initials(name)}
        </span>
      )}
    </span>
  )
}

/**
 * Up to four covers as one square: one fills it, two split it, three or four
 * make a 2×2. What an artist (their discography) and a playlist (the albums it
 * draws from) are drawn with — there is no artist photo in the library, and a
 * made-up one would be worse than their own records.
 */
export function CoverMosaic({
  urls,
  name,
  className,
  fallback,
}: {
  urls: string[]
  name: string
  className?: string
  fallback?: ReactNode
}) {
  // A cover that fails to load leaves the mosaic rather than showing a broken
  // glyph in one corner; with none left it is the fallback tile, as CoverArt is.
  const [broken, setBroken] = useState<Set<string>>(new Set())
  const covers = Array.from(new Set(urls.filter((url) => url && !broken.has(url)))).slice(0, 4)
  if (covers.length <= 1) {
    return <CoverArt url={covers[0] ?? ''} name={name} className={className} fallback={fallback} />
  }
  // Three covers would leave a hole in a 2×2; the first repeats into it so the
  // square stays whole.
  const tiles = covers.length === 3 ? [...covers, covers[0]] : covers
  return (
    <span
      className={clsx(
        'grid aspect-square w-full overflow-hidden bg-tile',
        tiles.length === 2 ? 'grid-cols-2' : 'grid-cols-2 grid-rows-2',
        className,
      )}
      role="img"
      aria-label={'Covers from ' + name}
      data-artwork="mosaic"
    >
      {tiles.map((url, i) => (
        <img
          key={i}
          className="h-full min-h-0 w-full object-cover"
          src={url}
          alt=""
          loading="lazy"
          onError={() => setBroken((was) => new Set(was).add(url))}
        />
      ))}
    </span>
  )
}

/** An artist's covers, newest record first — the order the mosaic leads with. */
export function artistCovers(artist: app.LibraryArtist): string[] {
  return [...artist.albums]
    .sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''))
    .map((album) => album.artworkUrl)
    .filter(Boolean)
}
