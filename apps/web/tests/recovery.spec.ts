import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { expect, test } from '@playwright/test';
import { guest, host, speaking } from './rider.ts';

const compose = (...args: string[]) => promisify(execFile)('docker', ['compose', '-f', '../../infra/compose/compose.yaml', ...args]);

test('riders rejoin on their own after the media server is lost, and mute is kept', async ({ browser }) => {
	test.setTimeout(100_000);
	const h = await host(browser);
	const g = await guest(browser, h.code);
	await h.page.getByRole('button', { name: 'Mic is live' }).click();
	await compose('stop', '--timeout', '1', 'livekit');
	try {
		for (const page of [h.page, g]) await expect(page.getByRole('status')).toHaveText('Reconnecting…', { timeout: 5000 });
	} finally {
		await compose('start', 'livekit');
	}
	for (const page of [h.page, g]) await expect(page.getByRole('status')).toHaveText('Connected', { timeout: 60_000 });
	await expect(speaking(h.page, 'Gus')).toBeVisible();
	await expect(h.page.getByRole('button', { name: 'You are muted' })).toBeVisible();
	await expect(speaking(g, 'Hana')).toHaveCount(0);
});
