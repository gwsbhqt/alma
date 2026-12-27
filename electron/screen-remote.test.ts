import { describe, expect, it } from 'vitest';
import {
    REMOTE_SCREEN_DISABLED_CLOSE_CODE,
    REMOTE_SCREEN_DISABLED_CODE,
    REMOTE_SCREEN_DISABLED_MESSAGE,
    remoteScreenDisabledErrorFrame,
    remoteScreenEnabled,
    remoteScreenEnabledIn,
} from './screen-remote';

describe('remoteScreenEnabled', () => {
    it('fails closed (OFF) by default', () => {
        expect(remoteScreenEnabled(undefined)).toBe(false);
        expect(remoteScreenEnabled(null)).toBe(false);
        expect(remoteScreenEnabled({})).toBe(false);
        expect(remoteScreenEnabled({ screen: null })).toBe(false);
        expect(remoteScreenEnabled({ screen: {} })).toBe(false);
        expect(remoteScreenEnabled({ screen: { remoteEnabled: false } })).toBe(false);
        expect(remoteScreenEnabled({ mobileRelay: { enabled: true } })).toBe(false);
    });

    it('enables only on explicit boolean true', () => {
        expect(remoteScreenEnabled({ screen: { remoteEnabled: true } })).toBe(true);
        expect(remoteScreenEnabled({ screen: { remoteEnabled: 1 } })).toBe(false);
        expect(remoteScreenEnabled({ screen: { remoteEnabled: 'true' } })).toBe(false);
        expect(remoteScreenEnabled({ screen: { remoteEnabled: {} } })).toBe(false);
    });

    it('reads stored settings JSON and fails closed on invalid input', () => {
        expect(remoteScreenEnabledIn(JSON.stringify({ screen: { remoteEnabled: true } }))).toBe(true);
        expect(remoteScreenEnabledIn(JSON.stringify({ screen: { remoteEnabled: false } }))).toBe(false);
        expect(remoteScreenEnabledIn(JSON.stringify({ general: {} }))).toBe(false);
        expect(remoteScreenEnabledIn(undefined)).toBe(false);
        expect(remoteScreenEnabledIn(null)).toBe(false);
        expect(remoteScreenEnabledIn('')).toBe(false);
        expect(remoteScreenEnabledIn('{not json')).toBe(false);
    });

    it('formats the disabled error frame and close constants', () => {
        expect(REMOTE_SCREEN_DISABLED_CLOSE_CODE).toBe(4403);
        expect(REMOTE_SCREEN_DISABLED_CODE).toBe('remote_screen_disabled');
        expect(JSON.parse(remoteScreenDisabledErrorFrame())).toEqual({
            type: 'error',
            code: REMOTE_SCREEN_DISABLED_CODE,
            message: REMOTE_SCREEN_DISABLED_MESSAGE,
        });
    });
});
