import { defineConfig } from '@playwright/test';
import { voiceFile } from './tests/voice.ts';

// Runs against the full stack from infra/compose, which must already be up.
export default defineConfig({
	testDir: 'tests',
	fullyParallel: true,
	workers: 3,
	timeout: 60_000,
	expect: { timeout: 15_000 },
	use: {
		actionTimeout: 15_000,
		baseURL: process.env.BASE_URL ?? 'https://localhost',
		ignoreHTTPSErrors: true,
		viewport: { width: 390, height: 844 },
		permissions: ['microphone'],
		launchOptions: { 
			args: [
				'--use-fake-device-for-media-stream',
				'--use-fake-ui-for-media-stream',
				`--use-file-for-fake-audio-capture=${voiceFile()}`,
				'--ignore-certificate-errors'
			]
		 }
	},
	projects: [
		{ name: 'ride', testMatch: 'ride.spec.ts' },
		// Restarts the media server, so it must not overlap with the other tests.
		{ name: 'recovery', testMatch: 'recovery.spec.ts', dependencies: ['ride'] }
	]
});
