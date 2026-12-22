import * as Sentry from '@sentry/sveltekit';
import { scrub } from '#lib/scrub.ts';

const environment = import.meta.env.VITE_SENTRY_ENVIRONMENT || 'production';

Sentry.init({
	dsn: import.meta.env.VITE_SENTRY_DSN, // nothing is sent without it
	environment,
	release: import.meta.env.VITE_SENTRY_RELEASE || undefined,
	tracesSampleRate: environment === 'production' ? 0.1 : 1,
	dataCollection: {
		userInfo: false,
		cookies: false,
		httpHeaders: { allow: ['user-agent'] },
		httpBodies: [],
		urlQueryParams: false
	},
	// LiveKit logs rider names and room details to the console.
	integrations: (defaults) => defaults.filter(({ name }) => name !== 'Console'),
	beforeSend: scrub,
	beforeSendSpan: scrub,
	beforeSendLog: scrub
});

export const handleError = Sentry.handleErrorWithSentry();
