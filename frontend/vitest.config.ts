import {defineConfig} from 'vitest/config'
import react from '@vitejs/plugin-react'

// The UI tests: components rendered in jsdom against mocked bindings. Kept
// apart from vite.config.ts so the app's build and dev server stay exactly as
// they were, and with no Tailwind plugin — the tests read roles and text, not
// styles.
export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    restoreMocks: true,
  },
})
