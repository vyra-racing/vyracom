import { expect, type Browser, type Page } from '@playwright/test';

/** Opens a page as a separate device, and fails the test on any script error or blocked resource. */
async function device(browser: Browser) {
	const page = await (await browser.newContext()).newPage();
	const problems: string[] = [];
	page.on('pageerror', (e) => problems.push(e.message));
	page.on('console', (m) => /Content Security Policy/i.test(m.text()) && problems.push(m.text()));
	return Object.assign(page, { problems });
}

export async function start(page: Page, enhanced = false) {
	if (enhanced) await page.getByLabel('Reduce wind and engine noise').check();
	await page.getByRole('button', { name: 'Allow microphone' }).click();
	await expect(page.getByText('Speak: the bar should move')).toBeVisible();
	await page.getByRole('button', { name: 'Start talking' }).click();
	await expect(page.getByRole('status')).toHaveText('Connected');
}

export async function host(browser: Browser, mode = 'open') {
	const page = await device(browser);
	await page.goto('/');
	await page.getByLabel('Your name').fill('Hana');
	await page.getByLabel('Ride name').fill('Alps');
	await page.getByLabel('Who can talk').selectOption(mode);
	await page.getByRole('button', { name: 'Create ride' }).click();
	await start(page);
	const code = (await page.locator('.code').textContent())!;
	return { page, code };
}

export async function guest(browser: Browser, invitation: string, enhanced = false) {
	const page = await device(browser);
	await page.goto('/');
	await page.getByLabel('Your name').fill('Gus');
	await page.getByLabel('Invitation code or link').fill(invitation);
	await page.getByRole('button', { name: 'Join ride' }).click();
	await start(page, enhanced);
	return page;
}

/** The media server reports a rider as speaking only when it receives their voice. */
export const speaking = (page: Page, name: string) => page.getByRole('listitem').filter({ hasText: name }).getByText('Speaking');

export const stat = (page: Page, name: string) => page.locator('dt').filter({ hasText: new RegExp(`^${name}$`) }).locator('+ dd');
