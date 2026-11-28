import {beforeEach, afterEach, describe, expect, it, vi} from 'vitest'
import {cleanup, fireEvent, render, screen, waitFor, within} from '@testing-library/react'

// The setup guide on a fresh profile: when it opens, what each provider card
// offers and how it connects, the YouTube upload step that can be skipped, and
// getting all the way through with nothing connected.

const bindings = vi.hoisted(() => ({
  GetAIServices: vi.fn(),
  GetAIService: vi.fn(),
  ListAIModels: vi.fn(),
  ConnectAIAccount: vi.fn(),
  ConnectAIKey: vi.fn(),
  DisconnectAI: vi.fn(),
  SetAIServiceModel: vi.fn(),
  SetDefaultAIService: vi.fn(),
  OpenURL: vi.fn(),
  GetMCPStatus: vi.fn(),
  ConnectMCPClient: vi.fn(),
  DisconnectMCPClient: vi.fn(),
  ListMCPTools: vi.fn(),
  GetYouTube: vi.fn(),
  ConnectYouTube: vi.fn(),
  DisconnectYouTube: vi.fn(),
  SaveYouTubeClient: vi.fn(),
  GetYouTubeMusic: vi.fn(),
  ConnectYouTubeMusic: vi.fn(),
  DisconnectYouTubeMusic: vi.fn(),
  GetSetting: vi.fn(),
  SetSetting: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {OnboardingHelper} from './OnboardingHelper'
import {shouldOpenOnboarding} from './firstRun'

const service = (over: {id: string; name: string} & Record<string, unknown>) => ({
  connected: false,
  mode: '',
  account: '',
  cliName: '',
  cliFound: false,
  cliPath: '',
  connectedAt: '',
  keysUrl: '',
  installUrl: '',
  default: false,
  model: '',
  maskedKey: '',
  ...over,
})

// A fresh profile: nothing connected. Claude's CLI is installed, ChatGPT's is
// not, Antigravity's is (and it has no API key to offer).
const fresh = () => [
  service({id: 'anthropic', name: 'Claude', cliName: 'claude', cliFound: true, keysUrl: 'https://keys/anthropic', installUrl: 'https://install/claude'}),
  service({id: 'openai', name: 'ChatGPT', cliName: 'codex', cliFound: false, keysUrl: 'https://keys/openai', installUrl: 'https://install/codex'}),
  service({id: 'gemini', name: 'Gemini', cliName: 'gemini', keysUrl: 'https://keys/gemini'}),
  service({id: 'antigravity', name: 'Antigravity', cliName: 'agy', cliFound: true, installUrl: 'https://install/agy'}),
  service({id: 'grok', name: 'Grok', keysUrl: 'https://keys/grok'}),
]

const noYouTube = {hasClient: false, clientId: '', connected: false, channelId: '', channelTitle: '', connectedAt: ''}

let services = fresh()

beforeEach(() => {
  services = fresh()
  bindings.GetAIServices.mockImplementation(async () => services)
  bindings.GetAIService.mockImplementation(async (id: string) => services.find((one) => one.id === id))
  bindings.ListAIModels.mockResolvedValue([])
  bindings.ConnectAIAccount.mockImplementation(async (id: string) => {
    services = services.map((one) =>
      one.id === id ? {...one, connected: true, mode: 'account', account: 'via ' + one.cliName} : one,
    )
    return services.find((one) => one.id === id)
  })
  bindings.GetYouTube.mockResolvedValue(noYouTube)
  bindings.GetMCPStatus.mockResolvedValue({toolCount: 12, clients: []})
  bindings.GetSetting.mockResolvedValue('')
  bindings.SetSetting.mockResolvedValue(undefined)
  bindings.OpenURL.mockResolvedValue(undefined)
})
afterEach(cleanup)

const next = (name: RegExp | string) => fireEvent.click(screen.getByRole('button', {name}))
const card = (name: string) => screen.getByRole('listitem', {name})

async function openAt(step: 'ai' | 'youtube') {
  const onClose = vi.fn()
  const onGo = vi.fn()
  render(<OnboardingHelper onClose={onClose} onGo={onGo} />)
  next(/get started/i)
  await screen.findByRole('listitem', {name: 'Claude'})
  if (step === 'youtube') next(/continue without ai/i)
  return {onClose, onGo}
}

describe('first run', () => {
  it('opens on a fresh profile with nothing connected', async () => {
    expect(await shouldOpenOnboarding()).toBe(true)
    expect(bindings.SetSetting).not.toHaveBeenCalled()
  })

  it('stays closed and settles to off for a profile that already has a provider', async () => {
    services = services.map((one) => (one.id === 'anthropic' ? {...one, connected: true} : one))
    expect(await shouldOpenOnboarding()).toBe(false)
    expect(bindings.SetSetting).toHaveBeenCalledWith('onboarding_helper', 'off')
  })

  it('follows the producer’s own answer from Preferences', async () => {
    bindings.GetSetting.mockResolvedValue('off')
    expect(await shouldOpenOnboarding()).toBe(false)
    bindings.GetSetting.mockResolvedValue('on')
    services = services.map((one) => ({...one, connected: true}))
    expect(await shouldOpenOnboarding()).toBe(true)
  })

  it('starts on a welcome that says every step is optional, with progress', () => {
    render(<OnboardingHelper onClose={vi.fn()} />)
    expect(screen.getByRole('heading', {name: /welcome to aimusicmaker/i})).toBeTruthy()
    expect(screen.getByText(/nothing here is required/i)).toBeTruthy()
    expect(screen.getByRole('progressbar', {name: /setup progress/i}).getAttribute('aria-valuenow')).toBe('1')
    expect(screen.getByText((_, el) => el?.tagName === 'SPAN' && el.textContent === 'Step 1 of 5')).toBeTruthy()
  })
})

describe('AI provider step', () => {
  it('features Claude, ChatGPT and Antigravity with what each is for and how to connect', async () => {
    await openAt('ai')
    expect(within(card('Claude')).getByText(/writes your artists, albums/i)).toBeTruthy()
    expect(within(card('Claude')).getByText(/claude code cli/i)).toBeTruthy()
    expect(within(card('ChatGPT')).getByText(/generates album artwork/i)).toBeTruthy()
    expect(within(card('ChatGPT')).getByText(/codex cli/i)).toBeTruthy()
    expect(within(card('Antigravity')).getByText(/youtube and youtube music links/i)).toBeTruthy()
    // Gemini and Grok are still there, folded under "More providers".
    expect(screen.getByText(/more providers: gemini, grok/i)).toBeTruthy()
  })

  it('recommends Antigravity for YouTube links, as a recommendation only', async () => {
    await openAt('ai')
    const agy = card('Antigravity')
    expect(within(agy).getByText('Recommended for YouTube links')).toBeTruthy()
    expect(within(agy).getByText(/a recommendation, not a requirement/i)).toBeTruthy()
    // Only the signed-in CLI: Antigravity has no key to paste.
    expect(within(agy).queryByRole('button', {name: /api key/i})).toBeNull()
    expect(within(card('Claude')).queryByText(/recommended/i)).toBeNull()
  })

  it('signs in with an installed CLI through the existing connection', async () => {
    await openAt('ai')
    fireEvent.click(within(card('Claude')).getByRole('button', {name: 'Sign in with claude'}))
    await waitFor(() => expect(bindings.ConnectAIAccount).toHaveBeenCalledWith('anthropic'))
    await within(card('Claude')).findByText('Signed-in CLI')
    expect(screen.getByRole('status').textContent).toMatch(/connected: claude/i)
    expect(screen.getByRole('button', {name: /^continue$/i})).toBeTruthy()
  })

  it('signs Antigravity in through its CLI', async () => {
    await openAt('ai')
    fireEvent.click(within(card('Antigravity')).getByRole('button', {name: 'Sign in with agy'}))
    await waitFor(() => expect(bindings.ConnectAIAccount).toHaveBeenCalledWith('antigravity'))
  })

  it('offers ChatGPT an API key or the codex install page when codex is missing', async () => {
    await openAt('ai')
    const gpt = card('ChatGPT')
    expect(within(gpt).queryByRole('button', {name: /sign in with codex/i})).toBeNull()
    expect(within(gpt).getByText(/is not installed yet/i)).toBeTruthy()
    fireEvent.click(within(gpt).getByRole('button', {name: /install codex/i}))
    expect(bindings.OpenURL).toHaveBeenCalledWith('https://install/codex')
  })

  it('opens the provider’s own key form in place, masked, and goes back to the list', async () => {
    await openAt('ai')
    fireEvent.click(within(card('ChatGPT')).getByRole('button', {name: /use an api key/i}))
    const field = (await screen.findByLabelText('API key')) as HTMLInputElement
    expect(field.type).toBe('password')
    expect(field.getAttribute('autocomplete')).toBe('off')
    expect(bindings.GetAIService).toHaveBeenCalledWith('openai')
    expect(bindings.ConnectAIKey).not.toHaveBeenCalled()
    next(/all providers/i)
    expect(await screen.findByRole('listitem', {name: 'ChatGPT'})).toBeTruthy()
  })
})

describe('YouTube upload step', () => {
  it('is optional, says it can wait, and tells uploads apart from links as inspiration', async () => {
    await openAt('youtube')
    expect(screen.getByRole('heading', {name: /upload videos to your youtube channel/i})).toBeTruthy()
    expect(screen.getByText(/connect it later in/i)).toBeTruthy()
    expect(screen.getByText(/not this step: links as inspiration/i)).toBeTruthy()
    expect(screen.getByText(/antigravity's job/i)).toBeTruthy()
    expect(screen.getByRole('button', {name: /skip for now/i})).toBeTruthy()
  })

  it('skips without touching the YouTube connection', async () => {
    await openAt('youtube')
    next(/skip for now/i)
    expect(await screen.findByRole('heading', {name: /let an assistant drive the app/i})).toBeTruthy()
    expect(bindings.ConnectYouTube).not.toHaveBeenCalled()
    expect(bindings.SaveYouTubeClient).not.toHaveBeenCalled()
  })

  it('opens the Settings client form in place, with the secret masked', async () => {
    await openAt('youtube')
    next(/set up uploads now/i)
    const secret = (await screen.findByLabelText('Client secret')) as HTMLInputElement
    expect(secret.type).toBe('password')
    // The YouTube Music cookie form is Settings-only; the guide is about uploads.
    expect(screen.queryByText(/youtube music library/i)).toBeNull()
    next(/back to youtube uploads/i)
    expect(await screen.findByText(/not this step: links as inspiration/i)).toBeTruthy()
  })

  it('shows the channel when it is already connected', async () => {
    bindings.GetYouTube.mockResolvedValue({...noYouTube, hasClient: true, connected: true, channelTitle: 'Night Shift'})
    await openAt('youtube')
    expect(await screen.findByText('Night Shift')).toBeTruthy()
    expect(screen.getByRole('button', {name: /^continue$/i})).toBeTruthy()
  })
})

describe('continuing without integrations', () => {
  it('reaches the end with nothing connected and finishes', async () => {
    const {onClose} = await openAt('youtube')
    next(/skip for now/i)
    next(/^continue$/i)
    expect(await screen.findByRole('heading', {name: /you're ready/i})).toBeTruthy()
    const summary = screen.getByRole('list', {name: /setup summary/i})
    expect(within(summary).getByText('Not connected yet')).toBeTruthy()
    expect(within(summary).getByText(/skipped — optional/i)).toBeTruthy()
    expect(within(summary).getAllByText('Settings → AI').length).toBeGreaterThan(0)
    expect(within(summary).getByText('Settings → YouTube')).toBeTruthy()
    // No artist interview to start without an AI; the library ways in remain.
    expect(screen.queryByRole('button', {name: /create an artist/i})).toBeNull()
    next(/^finish$/i)
    expect(bindings.SetSetting).toHaveBeenCalledWith('onboarding_helper', 'off')
    expect(onClose).toHaveBeenCalled()
    expect(bindings.ConnectAIAccount).not.toHaveBeenCalled()
    expect(bindings.ConnectAIKey).not.toHaveBeenCalled()
    expect(bindings.ConnectYouTube).not.toHaveBeenCalled()
    expect(bindings.ConnectMCPClient).not.toHaveBeenCalled()
  })

  it('skips the whole setup from the first page', () => {
    const onClose = vi.fn()
    render(<OnboardingHelper onClose={onClose} />)
    next(/skip setup/i)
    expect(bindings.SetSetting).toHaveBeenCalledWith('onboarding_helper', 'off')
    expect(onClose).toHaveBeenCalled()
  })

  it('leaves for Settings, where every integration can be set up later', async () => {
    const onGo = vi.fn()
    const onClose = vi.fn()
    render(<OnboardingHelper onClose={onClose} onGo={onGo} />)
    fireEvent.click(screen.getByRole('button', {name: /ready/i}))
    next(/open settings/i)
    expect(onClose).toHaveBeenCalled()
    expect(onGo).toHaveBeenCalledWith({view: 'settings-ai'})
  })

  it('offers Create an artist once a provider is connected', async () => {
    services = services.map((one) => (one.id === 'anthropic' ? {...one, connected: true, default: true} : one))
    const onGo = vi.fn()
    render(<OnboardingHelper onClose={vi.fn()} onGo={onGo} />)
    fireEvent.click(screen.getByRole('button', {name: /ready/i}))
    fireEvent.click(await screen.findByRole('button', {name: /create an artist/i}))
    expect(onGo).toHaveBeenCalledWith({view: 'artist-new'})
  })
})
