import {afterEach, describe, expect, it, vi} from 'vitest'
import {cleanup, render, screen, waitFor} from '@testing-library/react'

// Bug reports are filed and worked through Site Maker Pro's own task and report
// workflow, so the app-local ways in are gone: the top bar's button, the status
// bar's report count, the settings page for the queue, and the modal behind the
// button. These tests hold that line, and that an old route naming the page
// still lands somewhere.

const bindings = vi.hoisted(() => ({
  GetAIServices: vi.fn(async () => []),
  GetBuildInfo: vi.fn(async () => ({storeOk: true})),
  GetExtensionStatus: vi.fn(async () => ({exported: true, port: 8799})),
  GetMCPStatus: vi.fn(async () => ({clients: [], toolCount: 0})),
  OpenURL: vi.fn(),
}))
vi.mock('../../wailsjs/go/app/App', () => bindings)
vi.mock('../../wailsjs/runtime/runtime', () => ({EventsOn: () => () => {}}))

import {TopBar} from './TopBar'
import {StatusBar} from './StatusBar'
import {RETIRED_ROUTES, ROUTE_TITLES, SETTINGS_TABS} from '../navigation'

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('no app-local bug reporting', () => {
  it('has no Report a bug button in the top bar', () => {
    render(
      <TopBar
        crumbs={[{label: 'Home'}]}
        onCrumb={() => {}}
        canBack={false}
        canForward={false}
        onBack={() => {}}
        onForward={() => {}}
      />,
    )
    expect(screen.queryByRole('button', {name: /report a bug/i})).toBeNull()
    expect(screen.queryByText(/report a bug/i)).toBeNull()
    expect(screen.queryByLabelText(/open reports/i)).toBeNull()
  })

  it('has no reports segment in the status bar', async () => {
    render(<StatusBar onNavigate={() => {}} onOpenAlbum={() => {}} />)
    // The connection segments arrive after the first render; wait for one so
    // the bar is in its settled state before looking for what must not be there.
    await screen.findByRole('button', {name: /chrome extension exported/i})
    expect(screen.queryByRole('button', {name: /open report/i})).toBeNull()
    expect(screen.queryByText(/open report/i)).toBeNull()
    await waitFor(() => expect(bindings.GetMCPStatus).toHaveBeenCalled())
  })

  it('has no bug-report route or settings group', () => {
    expect(Object.keys(ROUTE_TITLES)).not.toContain('settings-bugs')
    expect(SETTINGS_TABS.map((tab) => tab.id)).not.toContain('settings-bugs')
    expect(SETTINGS_TABS.map((tab) => tab.label.toLowerCase())).not.toContain('bug reports')
    // A last route stored by an older build still opens a page.
    expect(RETIRED_ROUTES['settings-bugs']).toBe('settings-ai')
  })

  it('ships no bug-report modal or provider', () => {
    const files = Object.keys(import.meta.glob(['../bugs/**', '../settings/BugsPanel.tsx']))
    expect(files).toEqual([])
  })
})
