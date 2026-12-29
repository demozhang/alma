import { describe, expect, it } from 'vitest';
import { runForegroundCommand, DEFAULT_STALL_TIMEOUT_MS, DEFAULT_STALL_CHECK_INTERVAL_MS } from './shellManager';

// The 90s no-output guard was written to catch a command blocked on an
// interactive prompt. stdin is closed the instant the shell spawns, so such a
// prompt already gets EOF -- what "no output for 90s" actually describes is
// quiet work: a solver, a sleep, a build with quiet flags. Killing that and
// reporting "likely waiting for interactive input" is a false receipt, and it
// only ever stayed hidden because auto-promotion fired first at 60s.
//
// Now that an explicit `timeout` suppresses promotion (the caller named a
// deadline and gets to block for it), the guard becomes reachable -- so a
// caller that named a deadline must be able to turn it off.
//
// The kill path runs with real commands and real signals at a scaled
// threshold (stallTimeoutMs / stallCheckIntervalMs), so the suite pays seconds
// instead of minutes -- this file alone used to cost 285s of the CI unit run
// (55% of its vitest wall time). The production defaults are asserted below
// instead of waited out.

describe('foreground stall guard', () => {
    it('production defaults stay 90s of silence, checked every 10s', () => {
        expect(DEFAULT_STALL_TIMEOUT_MS).toBe(90_000);
        expect(DEFAULT_STALL_CHECK_INTERVAL_MS).toBe(10_000);
    });

    it('kills a silent command past the guard threshold', async () => {
        const result = await runForegroundCommand('sleep 20', 30_000, undefined, {
            stallTimeoutMs: 5_000,
            stallCheckIntervalMs: 1_000,
        });
        expect('promoted' in result).toBe(false);
        const run = result as Extract<typeof result, { timedOut: boolean }>;
        expect(run.timedOut).toBe(true);
        expect(run.stderr).toContain('no output for 5s');
    }, 30_000);

    it('lets a silent command run past the guard threshold when the caller named its own deadline', async () => {
        const start = Date.now();
        const result = await runForegroundCommand('sleep 8', 30_000, undefined, {
            disableStallGuard: true,
            stallTimeoutMs: 5_000,
        });
        expect('promoted' in result).toBe(false);
        const run = result as Extract<typeof result, { timedOut: boolean }>;
        expect(run.timedOut).toBe(false);
        expect(run.exitCode).toBe(0);
        // Ran silently past the window the guard would have killed at (5s).
        expect(Date.now() - start).toBeGreaterThan(5_000);
    }, 30_000);

    it('still honours the deadline itself when the guard is off', async () => {
        const result = await runForegroundCommand('sleep 20', 5_000, undefined, { disableStallGuard: true });
        const run = result as Extract<typeof result, { timedOut: boolean }>;
        expect(run.timedOut).toBe(true);
        expect(run.stderr).not.toContain('no output for');
    }, 30_000);
});
