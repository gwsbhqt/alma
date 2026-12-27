/**
 * Settings → Remote Access → "Allow remote screen" (settings.screen.remoteEnabled).
 * Strict opt-in (fail-closed): missing, non-boolean, or unreadable settings
 * reject `/ws/screen` and advertise `remoteScreen: false, display: false`.
 */

export const REMOTE_SCREEN_DISABLED_CODE = 'remote_screen_disabled';
export const REMOTE_SCREEN_DISABLED_MESSAGE = 'Remote screen is disabled on this computer';
export const REMOTE_SCREEN_DISABLED_CLOSE_CODE = 4403;

/** JSON error frame sent before closing `/ws/screen` when Remote Screen is disabled. */
export function remoteScreenDisabledErrorFrame(): string {
    return JSON.stringify({
        type: 'error',
        code: REMOTE_SCREEN_DISABLED_CODE,
        message: REMOTE_SCREEN_DISABLED_MESSAGE,
    });
}

/** Strict opt-in: only an explicit boolean `true` enables Remote Screen. */
export function remoteScreenEnabled(settings: unknown): boolean {
    if (!settings || typeof settings !== 'object') return false;
    const screen = (settings as { screen?: unknown }).screen;
    if (!screen || typeof screen !== 'object') return false;
    return (screen as { remoteEnabled?: unknown }).remoteEnabled === true;
}

/** Reads the stored settings JSON; missing or unreadable settings fail closed (false). */
export function remoteScreenEnabledIn(settingsData: string | undefined | null): boolean {
    if (!settingsData) return false;
    try {
        return remoteScreenEnabled(JSON.parse(settingsData));
    } catch {
        return false;
    }
}
