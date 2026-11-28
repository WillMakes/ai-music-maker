import {GetAIServices} from '../../wailsjs/go/app/App'
import {SETTING_KEYS, loadSetting, saveSetting} from '../lib/settings'

/**
 * Whether the setup guide (#127) opens at launch, decided once.
 *
 * "on" and "off" are the producer's own answer; unset is a fresh install, and a
 * fresh install is one with no AI connected yet. Without that check, everyone
 * already set up would get the guide once on the release that added it. A
 * profile that already has a provider is settled into "off" so Preferences
 * shows the real state from then on.
 */
export async function shouldOpenOnboarding(): Promise<boolean> {
  const value = await loadSetting(SETTING_KEYS.onboardingHelper)
  if (value === 'on') return true
  if (value === 'off') return false
  try {
    const services = (await GetAIServices()) ?? []
    if (services.some((one) => one.connected)) {
      void saveSetting(SETTING_KEYS.onboardingHelper, 'off')
      return false
    }
    return true
  } catch {
    // No backend (a plain browser): nothing to set up against.
    return false
  }
}
