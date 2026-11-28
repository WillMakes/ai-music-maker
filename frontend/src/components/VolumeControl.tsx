import {Volume1, Volume2, VolumeX} from 'lucide-react'
import {usePlayer} from '../player/PlayerProvider'

/**
 * The player's volume: a mute button, a slider and the level as a number.
 *
 * Shown wherever the player is, whatever it is doing — playing, paused, or
 * with nothing lined up — so the level can be set before the first song
 * rather than discovered at full blast. It moves the app's own output only;
 * the system volume is the producer's and stays where they left it.
 */
export function VolumeControl({className = ''}: {className?: string}) {
  const player = usePlayer()
  const percent = Math.round(player.volume * 100)
  const muted = player.volume === 0
  const Icon = muted ? VolumeX : player.volume < 0.5 ? Volume1 : Volume2

  return (
    <div className={'flex shrink-0 items-center gap-1.5 ' + className}>
      <button
        className={'sm-button sm-button-quiet px-2' + (muted ? ' text-accent' : '')}
        type="button"
        title={muted ? 'Unmute' : 'Mute'}
        aria-label={muted ? 'Unmute' : 'Mute'}
        aria-pressed={muted}
        onClick={player.toggleMute}
      >
        <Icon size={15} />
      </button>
      <input
        className="w-24 min-w-0 accent-accent"
        type="range"
        min={0}
        max={100}
        step={1}
        value={percent}
        aria-label="Volume"
        aria-valuetext={percent + '%'}
        onChange={(e) => player.setVolume(Number(e.target.value) / 100)}
      />
      <span className="w-9 shrink-0 text-right text-xs tabular-nums text-fg-muted">
        {percent}%
      </span>
    </div>
  )
}
