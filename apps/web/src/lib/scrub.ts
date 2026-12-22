/** Removes invitation secrets and LiveKit tokens, which travel in URLs, from anything sent to Sentry. */
export const scrub = <T>(data: T): T => JSON.parse(JSON.stringify(data).replace(/(#i=|access_token=)[\w.-]+/g, '$1[Filtered]'));
