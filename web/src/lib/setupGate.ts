import { isSetupRouteName, routePath, SETUP_ROUTE } from './routeTable'

/**
 * Pure route/setup gate rules for App.vue. Kept separate from the shell so the
 * legacy `needsCoS` behaviour (finished onboarding, cos missing) cannot regress
 * when the first-run setup changes.
 */
export function shouldShowSetup(
  isSetupRoute: boolean,
  needsCoS: boolean,
  onboardingCompleted: boolean | undefined,
): boolean {
  return isSetupRoute && !needsCoS && onboardingCompleted !== true
}

export type SetupRedirect = '/setup' | '/rooms' | null

const ROOMS_PATH = routePath({ name: 'leaders' }) as '/rooms'

export function setupRedirect(
  routeName: string | symbol | undefined,
  needsCoS: boolean,
  onboardingCompleted: boolean | undefined,
): SetupRedirect {
  // Existing instance without a cos: never re-run onboarding; land on /rooms
  // (one-time CoS entry) even when opened directly on /setup.
  if (needsCoS) return isSetupRouteName(routeName) ? ROOMS_PATH : null
  // Only a genuinely un-onboarded instance goes to /setup. `undefined` (old
  // hub without the field) keeps the legacy behaviour: no forced redirect.
  if (onboardingCompleted === false && !isSetupRouteName(routeName)) return SETUP_ROUTE.path
  if (onboardingCompleted === true && isSetupRouteName(routeName)) return ROOMS_PATH
  return null
}
