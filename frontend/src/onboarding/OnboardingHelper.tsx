import {useCallback, useEffect, useState, type ReactNode} from 'react'
import {
  ArrowRight,
  Bot,
  Check,
  ChevronLeft,
  Download,
  ExternalLink,
  KeyRound,
  Settings as SettingsIcon,
  Sparkles,
  Star,
  Youtube,
} from 'lucide-react'
import {
  ConnectAIAccount,
  ConnectMCPClient,
  DisconnectMCPClient,
  GetAIServices,
  GetMCPStatus,
  GetYouTube,
  OpenURL,
  SetDefaultAIService,
} from '../../wailsjs/go/app/App'
import {app} from '../../wailsjs/go/models'
import {Modal} from '../components/Modal'
import {StatusPill} from '../components/StatusPill'
import {AIServiceDetail} from '../settings/AIServiceDetail'
import {MCPClientPill} from '../settings/AIAssistants'
import {ProviderLogo} from '../settings/ProviderLogo'
import {YouTubeChannelSetup} from '../settings/YouTubePanel'
import {useDataChanged} from '../lib/dataChanged'
import {SETTING_KEYS, saveSetting} from '../lib/settings'
import {toMessage} from '../lib/errors'
import type {Route} from '../App'

/**
 * The setup guide that opens on a fresh profile (#127): a welcome, the AI
 * providers the app's features run on, the optional YouTube channel uploads go
 * to, the optional assistants that can drive the app over MCP, and a last page
 * of what is set up and where to start.
 *
 * Nothing in it is required. Every step can be passed without connecting
 * anything, and the last page says where each connection lives in Settings, so
 * skipping is never a dead end. Every connection goes through the mechanism
 * Settings already uses — a signed-in CLI, the provider page's key form opened
 * in place, the YouTube page's own client form opened in place — so the guide
 * holds no secret of its own and shows none back.
 *
 * Every way out — Finish, Skip setup, ×, Escape, the scrim — turns the helper
 * off, because a guide that comes back after being dismissed is nagging.
 * Preferences turns it back on.
 */

type StepId = 'welcome' | 'ai' | 'youtube' | 'assistants' | 'done'

const STEPS: {id: StepId; label: string; optional?: boolean}[] = [
  {id: 'welcome', label: 'Welcome'},
  {id: 'ai', label: 'AI provider'},
  {id: 'youtube', label: 'YouTube uploads', optional: true},
  {id: 'assistants', label: 'Assistants', optional: true},
  {id: 'done', label: 'Ready'},
]

export function OnboardingHelper({
  onClose,
  onGo,
}: {
  onClose: () => void
  /** Opens a page of the app; the guide closes first. */
  onGo?: (route: Route) => void
}) {
  const [step, setStep] = useState<StepId>('welcome')
  // A provider's own page, or the YouTube client form, opened inside a step.
  const [detail, setDetail] = useState('')
  const [services, setServices] = useState<app.AIServiceStatus[]>([])
  const [youtube, setYouTube] = useState<app.YouTubeStatus | null>(null)
  const [loadError, setLoadError] = useState('')

  const reloadServices = useCallback(() => {
    GetAIServices()
      .then((rows) => setServices(rows ?? []))
      .catch((err) => setLoadError(toMessage(err)))
  }, [])
  const reloadYouTube = useCallback(() => {
    GetYouTube()
      .then(setYouTube)
      .catch(() => setYouTube(null))
  }, [])
  useEffect(reloadServices, [reloadServices])
  useEffect(reloadYouTube, [reloadYouTube])
  useDataChanged(['ai_services'], reloadServices)
  useDataChanged(['youtube'], reloadYouTube)

  const finish = () => {
    void saveSetting(SETTING_KEYS.onboardingHelper, 'off')
    onClose()
  }
  const finishAndGo = (route: Route) => {
    finish()
    onGo?.(route)
  }

  const index = STEPS.findIndex((one) => one.id === step)
  const goTo = (next: StepId) => {
    setDetail('')
    // A provider page or the YouTube form may have connected something the
    // list has not heard about yet; the last page reads both.
    reloadServices()
    reloadYouTube()
    setStep(next)
  }
  const next = () => goTo(STEPS[Math.min(index + 1, STEPS.length - 1)].id)
  const back = () => goTo(STEPS[Math.max(index - 1, 0)].id)

  const anyAI = services.some((one) => one.connected)
  const nextLabel = (() => {
    switch (step) {
      case 'welcome':
        return 'Get started'
      case 'ai':
        return anyAI ? 'Continue' : 'Continue without AI'
      case 'youtube':
        return youtube?.connected ? 'Continue' : 'Skip for now'
      case 'assistants':
        return 'Continue'
      default:
        return 'Finish'
    }
  })()

  return (
    <Modal
      title="Set up AIMusicMaker"
      wide
      onClose={finish}
      footer={
        <>
          {step !== 'done' && (
            <button className="sm-button sm-button-quiet mr-auto" type="button" onClick={finish}>
              Skip setup
            </button>
          )}
          {index > 0 && (
            <button
              className={'sm-button sm-button-quiet' + (step === 'done' ? ' mr-auto' : '')}
              type="button"
              onClick={back}
            >
              Back
            </button>
          )}
          <button
            className="sm-button sm-button-primary"
            type="button"
            onClick={step === 'done' ? finish : next}
          >
            {nextLabel}
            {step !== 'done' && <ArrowRight size={15} />}
          </button>
        </>
      }
    >
      <Progress step={step} onPick={goTo} />

      {step === 'welcome' && <WelcomeStep />}

      {step === 'ai' &&
        (detail ? (
          <div className="space-y-4">
            <BackLink onClick={() => setDetail('')}>All providers</BackLink>
            <AIServiceDetail serviceId={detail} />
          </div>
        ) : (
          <ProvidersStep
            services={services}
            error={loadError}
            onChanged={reloadServices}
            onOpen={setDetail}
          />
        ))}

      {step === 'youtube' &&
        (detail === 'youtube' ? (
          <div className="space-y-4">
            <BackLink onClick={() => goTo('youtube')}>Back to YouTube uploads</BackLink>
            <YouTubeChannelSetup />
          </div>
        ) : (
          <YouTubeStep status={youtube} onSetUp={() => setDetail('youtube')} />
        ))}

      {step === 'assistants' && <AssistantsStep />}

      {step === 'done' && (
        <DoneStep services={services} youtube={youtube} onGo={finishAndGo} />
      )}
    </Modal>
  )
}

/** Where the producer is, how far there is to go, and which steps can be passed. */
function Progress({step, onPick}: {step: StepId; onPick: (step: StepId) => void}) {
  const index = STEPS.findIndex((one) => one.id === step)
  return (
    <div className="mb-5 space-y-3">
      <div className="flex items-baseline justify-between text-xs text-fg-muted">
        <span>
          Step <span className="tabular-nums">{index + 1}</span> of{' '}
          <span className="tabular-nums">{STEPS.length}</span>
        </span>
        <span>Every step can be skipped and set up later in Settings.</span>
      </div>
      <div
        className="h-1 overflow-hidden rounded-full bg-tile"
        role="progressbar"
        aria-label="Setup progress"
        aria-valuemin={1}
        aria-valuemax={STEPS.length}
        aria-valuenow={index + 1}
      >
        <div
          className="h-full rounded-full bg-accent transition-all"
          style={{width: `${((index + 1) / STEPS.length) * 100}%`}}
        />
      </div>
      <ol className="flex flex-wrap items-center gap-2 text-xs" aria-label="Setup steps">
        {STEPS.map((one, i) => {
          const on = one.id === step
          const past = i < index
          return (
            <li key={one.id}>
              <button
                type="button"
                aria-current={on ? 'step' : undefined}
                className={
                  'flex items-center gap-1.5 rounded-full border px-2.5 py-1 ' +
                  (on
                    ? 'border-accent bg-accent text-accent-fg'
                    : past
                      ? 'border-accent text-fg hover:bg-surface-hover'
                      : 'border-edge text-fg-muted hover:bg-surface-hover')
                }
                onClick={() => onPick(one.id)}
              >
                {past ? <Check size={12} /> : <span className="tabular-nums">{i + 1}</span>}
                {one.label}
                {one.optional && <span className="opacity-70">(optional)</span>}
              </button>
            </li>
          )
        })}
      </ol>
    </div>
  )
}

function BackLink({onClick, children}: {onClick: () => void; children: ReactNode}) {
  return (
    <button className="sm-button sm-button-quiet" type="button" onClick={onClick}>
      <ChevronLeft size={15} />
      {children}
    </button>
  )
}

function WelcomeStep() {
  const items: {icon: ReactNode; title: string; body: string; optional?: boolean}[] = [
    {
      icon: <Sparkles size={18} />,
      title: 'Connect an AI provider',
      body: 'Claude, ChatGPT or Antigravity does the writing: artists, albums, Suno prompts and lyrics.',
    },
    {
      icon: <Youtube size={18} />,
      title: 'Connect your YouTube channel',
      body: 'Only if you want to upload rendered music videos from here.',
      optional: true,
    },
    {
      icon: <Bot size={18} />,
      title: 'Let an assistant drive the app',
      body: 'Claude Code, Codex and others can use AIMusicMaker for you.',
      optional: true,
    },
  ]
  return (
    <div className="space-y-5">
      <div className="space-y-2">
        <h3 className="text-xl font-semibold">Welcome to AIMusicMaker</h3>
        <p className="text-sm text-fg-muted">
          Plan a record with an AI, make it in Suno, and keep the songs that come back in your own
          library. This takes a couple of minutes. Nothing here is required — skip anything and
          find it again later in <strong className="text-fg">Settings</strong>.
        </p>
      </div>
      <ul className="space-y-3">
        {items.map((item) => (
          <li key={item.title} className="flex items-start gap-3 rounded-xl border border-edge bg-surface p-4">
            <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-tile text-accent">
              {item.icon}
            </span>
            <span className="min-w-0">
              <span className="flex flex-wrap items-center gap-2 font-semibold">
                {item.title}
                {item.optional && <StatusPill tone="muted">Optional</StatusPill>}
              </span>
              <span className="mt-0.5 block text-sm text-fg-muted">{item.body}</span>
            </span>
          </li>
        ))}
      </ul>
      <p className="text-xs text-fg-muted">
        Your music library, Suno imports and playback work without any of these.
      </p>
    </div>
  )
}

/**
 * What each featured provider is for and how it connects here, in plain words:
 * otherwise the producer learns it from an error the first time they try. The
 * artwork and link-research lines match the backend's own gates (renderCover,
 * AnalyzeMusicURL).
 */
const FEATURED: Record<string, {enables: string; how: string; recommend?: string}> = {
  anthropic: {
    enables: 'Writes your artists, albums, Suno style prompts and lyrics in the interviews.',
    how: 'Sign in with the Claude Code CLI (claude) to use your Claude subscription, or paste an Anthropic API key.',
  },
  openai: {
    enables:
      'Can run the interviews too, and is the one provider that generates album artwork.',
    how: 'Sign in with the Codex CLI (codex) to use your ChatGPT plan, or paste an OpenAI API key.',
  },
  antigravity: {
    enables:
      'Researches the YouTube and YouTube Music links you paste as inspiration — what the song is and how it sounds — so interviews and style edits can build on them.',
    how: 'Sign in with the Antigravity CLI (agy). There is no API key for it.',
    recommend: 'Recommended for YouTube links',
  },
}
const FEATURED_ORDER = ['anthropic', 'openai', 'antigravity']

function ProvidersStep({
  services,
  error: loadError,
  onChanged,
  onOpen,
}: {
  services: app.AIServiceStatus[]
  error: string
  onChanged: () => void
  onOpen: (serviceId: string) => void
}) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')

  const act = async (id: string, work: () => Promise<unknown>) => {
    setBusy(id)
    setError('')
    try {
      await work()
      onChanged()
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBusy('')
    }
  }

  const featured = FEATURED_ORDER.map((id) => services.find((one) => one.id === id)).filter(
    (one): one is app.AIServiceStatus => !!one,
  )
  const others = services.filter((one) => !FEATURED_ORDER.includes(one.id))
  const connected = services.filter((one) => one.connected)

  const card = (service: app.AIServiceStatus) => (
    <ProviderCard
      key={service.id}
      service={service}
      busy={busy === service.id}
      onSignIn={() => void act(service.id, () => ConnectAIAccount(service.id))}
      onOpen={() => onOpen(service.id)}
      onStar={() => void act(service.id, () => SetDefaultAIService(service.id))}
    />
  )

  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <h3 className="text-lg font-semibold">Connect an AI provider</h3>
        <p className="text-sm text-fg-muted">
          One is enough to start. A signed-in CLI uses the subscription you already pay for; an API
          key bills that provider&apos;s developer account. Keys are checked with the provider,
          masked as you type, and never shown again.
        </p>
      </div>
      {(error || loadError) && <p className="text-sm text-danger">{error || loadError}</p>}
      <ul className="space-y-3">{featured.map(card)}</ul>
      {others.length > 0 && (
        <details className="rounded-xl border border-edge bg-surface">
          <summary className="cursor-pointer px-4 py-3 text-sm font-medium">
            More providers: {others.map((one) => one.name).join(', ')}
          </summary>
          <ul className="space-y-3 border-t border-edge p-3">{others.map(card)}</ul>
        </details>
      )}
      <p className="rounded-lg bg-tile px-3 py-2 text-xs text-fg-muted" role="status">
        {connected.length > 0
          ? `Connected: ${connected.map((one) => one.name).join(', ')}. Add more any time in Settings → AI.`
          : 'Nothing connected yet. You can continue without one — interviews and artwork wait until you connect a provider in Settings → AI.'}
      </p>
    </div>
  )
}

function ProviderCard({
  service,
  busy,
  onSignIn,
  onOpen,
  onStar,
}: {
  service: app.AIServiceStatus
  busy: boolean
  onSignIn: () => void
  onOpen: () => void
  onStar: () => void
}) {
  const about = FEATURED[service.id]
  return (
    <li
      aria-label={service.name}
      className={
        'flex flex-col gap-3 rounded-xl border bg-surface p-4 sm:flex-row sm:items-start ' +
        (service.connected ? 'border-accent' : 'border-edge')
      }
    >
      <span className="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg bg-tile">
        <ProviderLogo id={service.id} size={24} />
      </span>
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold">{service.name}</span>
          {service.connected ? (
            <StatusPill tone="ok">
              {service.mode === 'account' ? 'Signed-in CLI' : 'API key'}
            </StatusPill>
          ) : (
            <StatusPill tone="muted">Not connected</StatusPill>
          )}
          {about?.recommend && (
            <span className="rounded-full bg-accent px-2 py-0.5 text-[11px] font-medium text-accent-fg">
              {about.recommend}
            </span>
          )}
          {service.connected && (
            <button
              className="sm-button sm-button-quiet ml-auto border-0 px-1.5 py-1"
              type="button"
              title={service.default ? 'Used for new AI work' : 'Use this for new AI work'}
              aria-label={service.default ? 'The default provider' : 'Make default'}
              disabled={service.default || busy}
              onClick={onStar}
            >
              <Star
                size={16}
                className={service.default ? 'text-accent' : 'text-fg-muted'}
                fill={service.default ? 'currentColor' : 'none'}
              />
            </button>
          )}
        </div>
        {about ? (
          <>
            <p className="text-sm">{about.enables}</p>
            <p className="text-xs text-fg-muted">
              {service.connected ? service.account || 'Connected' : about.how}
              {!service.connected && service.cliName && (
                <>
                  {' '}
                  <span className="font-mono">{service.cliName}</span>
                  {service.cliFound ? ' is installed on this computer.' : ' is not installed yet.'}
                </>
              )}
            </p>
            {about.recommend && (
              <p className="text-xs text-fg-muted">
                A recommendation, not a requirement: without it everything else works, and pasted
                links are still kept, just not researched.
              </p>
            )}
          </>
        ) : (
          <p className="text-xs text-fg-muted">
            {service.connected
              ? service.account || 'Connected'
              : 'Can run the interviews. ' + describeWay(service)}
          </p>
        )}
        <div className="flex flex-wrap gap-2 pt-2">
          <ProviderAction service={service} busy={busy} onSignIn={onSignIn} onOpen={onOpen} />
        </div>
      </div>
    </li>
  )
}

function describeWay(service: app.AIServiceStatus): string {
  if (service.cliName && service.cliFound) return service.cliName + ' is installed.'
  if (service.cliName)
    return 'Sign in with ' + service.cliName + (service.keysUrl ? ', or use an API key.' : '.')
  return 'API key only.'
}

/**
 * The card's buttons: the likeliest way to connect as the big one. A CLI that
 * is already on the machine is a single click; one that is not is a key or an
 * install page. The key form is Settings → AI's own page, opened in place.
 */
function ProviderAction({
  service,
  busy,
  onSignIn,
  onOpen,
}: {
  service: app.AIServiceStatus
  busy: boolean
  onSignIn: () => void
  onOpen: () => void
}) {
  if (service.connected) {
    return (
      <button className="sm-button sm-button-quiet" type="button" onClick={onOpen}>
        <Check size={15} />
        Manage
      </button>
    )
  }
  const keyButton = service.keysUrl && (
    <button
      className={'sm-button ' + (service.cliFound ? 'sm-button-quiet' : 'sm-button-primary')}
      type="button"
      onClick={onOpen}
    >
      <KeyRound size={15} />
      Use an API key
    </button>
  )
  return (
    <>
      {service.cliName && service.cliFound && (
        <button className="sm-button sm-button-primary" type="button" disabled={busy} onClick={onSignIn}>
          {busy ? 'Connecting…' : 'Sign in with ' + service.cliName}
        </button>
      )}
      {keyButton}
      {service.cliName && !service.cliFound && service.installUrl && (
        <button
          className={'sm-button ' + (service.keysUrl ? 'sm-button-quiet' : 'sm-button-primary')}
          type="button"
          onClick={() => void OpenURL(service.installUrl).catch(() => {})}
        >
          <ExternalLink size={15} />
          Install {service.cliName}
        </button>
      )}
    </>
  )
}

/**
 * The upload connection, said to be optional in every way it can be: it is the
 * one connection here that takes real setup (a Google Cloud client of the
 * producer's own), and the one most often confused with using YouTube links as
 * inspiration, which is Antigravity's job and needs none of it.
 */
function YouTubeStep({status, onSetUp}: {status: app.YouTubeStatus | null; onSetUp: () => void}) {
  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <h3 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
          Upload videos to your YouTube channel
          <StatusPill tone="muted">Optional</StatusPill>
        </h3>
        <p className="text-sm text-fg-muted">
          Connect your channel and an album can upload its rendered music video there, and show
          how it is doing. Skip this if you don&apos;t upload from here — nothing else depends on
          it, and you can connect it later in <strong className="text-fg">Settings → YouTube</strong>.
        </p>
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <div className="rounded-xl border border-edge bg-surface p-4">
          <p className="flex items-center gap-2 text-sm font-semibold">
            <Youtube size={15} />
            This step: uploading
          </p>
          <p className="mt-1 text-xs text-fg-muted">
            Lets AIMusicMaker post videos to a channel you own. It needs your Google sign-in and an
            OAuth client you make in Google Cloud (about ten minutes, once).
          </p>
        </div>
        <div className="rounded-xl border border-edge bg-surface p-4">
          <p className="flex items-center gap-2 text-sm font-semibold">
            <ProviderLogo id="antigravity" size={15} />
            Not this step: links as inspiration
          </p>
          <p className="mt-1 text-xs text-fg-muted">
            Pasting YouTube or YouTube Music links into an interview needs no YouTube connection.
            Having them researched is Antigravity&apos;s job, in the AI provider step.
          </p>
        </div>
      </div>

      {status?.connected ? (
        <p className="flex items-center gap-2 text-sm" role="status">
          <StatusPill tone="ok">Connected</StatusPill>
          Uploads go to <strong>{status.channelTitle}</strong>.
        </p>
      ) : (
        <div className="flex flex-wrap items-center gap-3">
          <button className="sm-button sm-button-quiet" type="button" onClick={onSetUp}>
            <Youtube size={15} />
            {status?.hasClient ? 'Sign in to your channel' : 'Set up uploads now'}
          </button>
          <span className="text-xs text-fg-muted">Or press Skip for now — this can wait.</span>
        </div>
      )}
    </div>
  )
}

/** The provider whose mark an MCP client wears: each client is one of theirs. */
const CLIENT_LOGO: Record<string, string> = {
  'claude-code': 'anthropic',
  'claude-desktop': 'anthropic',
  codex: 'openai',
  'gemini-cli': 'gemini',
  antigravity: 'antigravity',
  grok: 'grok',
}

function AssistantsStep() {
  const [status, setStatus] = useState<app.MCPStatus | null>(null)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    GetMCPStatus()
      .then(setStatus)
      .catch((err) => setError(toMessage(err)))
  }, [])

  const act = async (id: string, work: Promise<app.MCPStatus>) => {
    setBusy(id)
    setError('')
    try {
      setStatus(await work)
    } catch (err) {
      setError(toMessage(err))
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <h3 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
          Let an assistant drive the app
          <StatusPill tone="muted">Optional</StatusPill>
        </h3>
        <p className="text-sm text-fg-muted">
          Different from the provider step: that is the AI AIMusicMaker uses. This lets an AI app you
          chat in — Claude Code, Codex and others — use AIMusicMaker for you
          {status ? <>, through {status.toolCount} tools</> : null}. Connecting writes one entry
          named <span className="font-mono">aimusicmaker</span> into that assistant&apos;s own config
          and leaves the rest alone; restart the assistant to pick it up. Also in{' '}
          <strong className="text-fg">Settings → AI</strong>.
        </p>
      </div>
      {error && <p className="text-sm text-danger">{error}</p>}
      {!status ? (
        !error && <p className="text-sm text-fg-muted">Loading…</p>
      ) : (
        <ul className="grid gap-3 sm:grid-cols-2">
          {status.clients.map((client) => {
            const ready = client.present && !client.problem
            const done = client.connected && client.current
            return (
              <li
                key={client.id}
                className={
                  'flex flex-col gap-3 rounded-xl border bg-surface p-4 ' +
                  (done ? 'border-accent' : 'border-edge')
                }
              >
                <div className="flex items-start gap-3">
                  <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-tile">
                    <ProviderLogo id={CLIENT_LOGO[client.id] ?? ''} size={22} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold">{client.name}</span>
                      <MCPClientPill client={client} />
                    </span>
                    <span className="mt-0.5 block truncate text-xs text-fg-muted">
                      {client.problem ||
                        (client.present ? client.path : 'Run it once and it will show up here')}
                    </span>
                  </span>
                </div>
                {ready && (
                  <div className="mt-auto flex flex-wrap gap-2">
                    {done ? (
                      <button
                        className="sm-button sm-button-quiet"
                        type="button"
                        disabled={busy === client.id}
                        onClick={() => void act(client.id, DisconnectMCPClient(client.id))}
                      >
                        Remove
                      </button>
                    ) : (
                      <button
                        className="sm-button sm-button-primary"
                        type="button"
                        disabled={busy === client.id}
                        onClick={() => void act(client.id, ConnectMCPClient(client.id))}
                      >
                        {busy === client.id
                          ? 'Connecting…'
                          : client.connected
                            ? 'Point it here'
                            : 'Connect ' + client.name}
                      </button>
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}

/** What is set up, what was skipped and where it lives, and the first things to do. */
function DoneStep({
  services,
  youtube,
  onGo,
}: {
  services: app.AIServiceStatus[]
  youtube: app.YouTubeStatus | null
  onGo: (route: Route) => void
}) {
  const connected = services.filter((one) => one.connected)
  const antigravity = services.find((one) => one.id === 'antigravity')
  const rows: {label: string; done: boolean; state: string; where: string}[] = [
    {
      label: 'AI provider',
      done: connected.length > 0,
      state: connected.length > 0 ? connected.map((one) => one.name).join(', ') : 'Not connected yet',
      where: 'Settings → AI',
    },
    {
      label: 'YouTube links as inspiration',
      done: !!antigravity?.connected,
      state: antigravity?.connected ? 'Antigravity is connected' : 'Optional — connect Antigravity',
      where: 'Settings → AI',
    },
    {
      label: 'YouTube uploads',
      done: !!youtube?.connected,
      state: youtube?.connected ? youtube.channelTitle || 'Connected' : 'Skipped — optional',
      where: 'Settings → YouTube',
    },
  ]
  return (
    <div className="space-y-5">
      <div className="space-y-1">
        <h3 className="text-xl font-semibold">You&apos;re ready</h3>
        <p className="text-sm text-fg-muted">
          {connected.length > 0
            ? 'Everything you connected is saved. Anything you skipped is waiting in Settings.'
            : 'You can use your library now. Connect an AI provider in Settings → AI when you want to plan an artist.'}
        </p>
      </div>
      <ul className="divide-y divide-edge rounded-xl border border-edge bg-surface" aria-label="Setup summary">
        {rows.map((row) => (
          <li key={row.label} className="flex items-center gap-3 px-4 py-3 text-sm">
            <span
              className={
                'flex h-6 w-6 shrink-0 items-center justify-center rounded-full ' +
                (row.done ? 'bg-accent text-accent-fg' : 'border border-edge text-fg-muted')
              }
              aria-hidden
            >
              {row.done ? <Check size={13} /> : <span className="h-1.5 w-1.5 rounded-full bg-current" />}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block font-medium">{row.label}</span>
              <span className="block text-xs text-fg-muted">{row.state}</span>
            </span>
            <span className="text-xs text-fg-muted">{row.where}</span>
          </li>
        ))}
      </ul>
      <div className="space-y-2">
        <p className="text-sm font-medium">Where to start</p>
        <div className="flex flex-wrap gap-2">
          {connected.length > 0 && (
            <button className="sm-button sm-button-quiet" type="button" onClick={() => onGo({view: 'artist-new'})}>
              <Sparkles size={15} />
              Create an artist
            </button>
          )}
          <button className="sm-button sm-button-quiet" type="button" onClick={() => onGo({view: 'suno-imports'})}>
            <Download size={15} />
            Import from Suno
          </button>
          <button className="sm-button sm-button-quiet" type="button" onClick={() => onGo({view: 'settings-ai'})}>
            <SettingsIcon size={15} />
            Open Settings
          </button>
        </div>
        <p className="text-xs text-fg-muted">
          To see this guide again, turn on Onboarding Helper in Settings → Preferences.
        </p>
      </div>
    </div>
  )
}
