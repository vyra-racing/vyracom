import { expect, test } from '@playwright/test';
import { scrub } from '../src/lib/scrub.ts';
import { guest, host, speaking, start, stat } from './rider.ts';

test('secrets in URLs never reach Sentry', () => {
	const sent = scrub({ url: 'https://localhost/#i=abc_123', spans: [{ to: '/rtc?access_token=ey.J-x.y_z&sdk=js' }] });
	expect(sent).toEqual({ url: 'https://localhost/#i=[Filtered]', spans: [{ to: '/rtc?access_token=[Filtered]&sdk=js' }] });
});

test('two riders talk, and the host moderates', async ({ browser }) => {
	const h = await host(browser);
	const g = await guest(browser, h.code);
	await expect(h.page.getByText('Riders, 2 connected')).toBeVisible();
	await expect(speaking(h.page, 'Gus')).toBeVisible();
	await expect(speaking(g, 'Hana')).toBeVisible();
	await g.getByText('Diagnostics').click();
	await expect(stat(g, 'Receiving')).toHaveText(/^[1-9]\d* kbit/);
	await expect(stat(g, 'Round trip')).toHaveText(/^\d+ ms/);
	await expect(g.getByText('Host controls')).toHaveCount(0);

	await g.getByRole('button', { name: 'Mic is live' }).click();
	await expect(g.getByRole('button', { name: 'You are muted' })).toBeVisible();
	await expect(speaking(h.page, 'Gus')).toHaveCount(0);

	await h.page.getByText('Host controls').click();
	await h.page.getByRole('button', { name: 'Set to listen only' }).click();
	await expect(g.getByRole('button', { name: 'Listen only' })).toBeDisabled();
	await h.page.getByRole('button', { name: 'Allow to speak' }).click();
	// The rider muted themselves, so being allowed to speak must not open the microphone.
	await expect(g.getByRole('button', { name: 'You are muted' })).toBeVisible();
	await g.getByRole('button', { name: 'You are muted' }).click();
	await expect(speaking(h.page, 'Gus')).toBeVisible();

	h.page.on('dialog', (d) => d.accept());
	await h.page.getByRole('button', { name: 'Remove' }).click();
	await expect(g.getByRole('heading', { name: 'Ride over' })).toBeVisible();
	await expect(h.page.getByText('Riders, 1 connected')).toBeVisible();

	// A removed rider can be invited back.
	await g.getByRole('link', { name: 'Back to start' }).click();
	await g.getByLabel('Invitation code or link').fill(h.code);
	await g.getByRole('button', { name: 'Join ride' }).click();
	await start(g);
	await expect(h.page.getByText('Riders, 2 connected')).toBeVisible();
	expect([...h.page.problems, ...g.problems]).toEqual([]);
});

test('a link hides its secret, and a reload keeps the same rider', async ({ browser }) => {
	const h = await host(browser);
	await h.page.evaluate(() => {
		Object.defineProperty(navigator, 'share', { value: async (d: ShareData) => ((window as any).shared = d.url) });
	});
	await h.page.getByRole('button', { name: 'Share link' }).click();
	const link = await h.page.evaluate(() => (window as any).shared as string);
	const page = await (await browser.newContext()).newPage();
	await page.goto(link);
	await expect(page.getByText('You are invited to a ride')).toBeVisible();
	expect(page.url()).not.toContain('#');
	await page.getByLabel('Your name').fill('Gus');
	await page.getByRole('button', { name: 'Join ride' }).click();
	await start(page);
	await page.reload();
	await start(page);
	await expect(h.page.getByText('Riders, 2 connected')).toBeVisible();
	await expect(h.page.getByRole('listitem')).toHaveCount(2);
});

test('moderated mode opens a microphone only with a slot', async ({ browser }) => {
	const h = await host(browser, 'moderated');
	const g = await guest(browser, h.code);
	await g.getByRole('button', { name: 'Listening' }).click();
	await expect(g.getByRole('button', { name: 'Mic is live' })).toBeVisible();
	await expect(speaking(h.page, 'Gus')).toBeVisible();
	await expect(h.page.getByText('1 of 4 speaking slots in use')).toBeVisible();
	await g.getByRole('button', { name: 'Give up slot' }).click();
	await expect(g.getByRole('button', { name: 'Listening' })).toBeVisible();

	// Push to talk takes a slot while held and returns it on release.
	await g.getByText('Audio settings').click();
	await g.getByLabel('Push to talk').check();
	const button = g.getByRole('button', { name: /Hold to speak|Release to stop|Asking/ });
	await button.scrollIntoViewIfNeeded();
	await button.hover();
	await g.mouse.down();
	await expect(button).toContainText('Mic is live');
	await expect(speaking(h.page, 'Gus')).toBeVisible();
	await g.mouse.up();
	await expect(button).toContainText('Hold to speak');
	await expect(h.page.getByText('0 of 4 speaking slots in use')).toBeVisible();
	expect([...h.page.problems, ...g.problems]).toEqual([]);
});

test('enhanced mode runs RNNoise and still sends audio', async ({ browser }) => {
	const h = await host(browser);
	const g = await guest(browser, h.code, true);
	await g.getByText('Diagnostics').click();
	await expect(stat(g, 'Noise reduction')).toHaveText('Enhanced (RNNoise)');
	await expect(stat(g, 'Sending')).toHaveText(/^[1-9]\d* kbit/);
	expect(g.problems).toEqual([]);
});

test('the start page opens without a network once installed', async ({ browser }) => {
	const context = await browser.newContext();
	const page = await context.newPage();
	await page.goto('/');
	await page.evaluate(() => navigator.serviceWorker.ready);
	await page.reload();
	await context.setOffline(true);
	await page.reload();
	await expect(page.getByRole('heading', { name: 'Create a ride' })).toBeVisible();
	const cached = await page.evaluate(async () => {
		const urls = [];
		for (const name of await caches.keys()) urls.push(...(await (await caches.open(name)).keys()).map((r) => r.url));
		return urls;
	});
	expect(cached.filter((url) => url.includes('/v1/'))).toEqual([]);
});
