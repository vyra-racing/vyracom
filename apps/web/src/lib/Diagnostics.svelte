<script lang="ts">
	import { session } from './session.svelte.ts';

	const dsp = { standard: 'Browser', enhanced: 'Enhanced (RNNoise)', fallback: 'Browser, because enhanced mode failed' };
	const support = [
		['Enhanced noise reduction', 'AudioWorkletNode' in window],
		['Keep screen on', 'wakeLock' in navigator],
		['Headset buttons', 'mediaSession' in navigator]
	] as const;
	const installed = matchMedia('(display-mode: standalone)').matches;
	const s = $derived(session.stats);
	const rows = $derived([
		['Microphone', session.micLabel || 'Not exposed by the browser'],
		['Noise reduction', dsp[session.dsp]],
		['Opened as', installed ? 'Installed app' : 'Browser tab'],
		['Round trip', s?.rttMs === undefined ? 'Unknown' : `${s.rttMs} ms`],
		['Jitter', s ? `${s.jitterMs} ms` : 'Unknown'],
		['Packets lost', s ? `${s.lossPct} %` : 'Unknown'],
		['Audio concealed', s ? `${s.concealedPct} %` : 'Unknown'],
		['Sending', s ? `${s.upKbps} kbit/s` : 'Unknown'],
		['Receiving', s ? `${s.downKbps} kbit/s` : 'Unknown'],
		['Voice data used', s ? `${s.totalMb} MB` : 'Unknown'],
		['Headset button actions', session.mediaActions.join(', ') || 'Off'],
		...support.map(([name, ok]) => [name, ok ? 'Supported' : 'Not supported'])
	]);
</script>

<details>
	<summary>Diagnostics</summary>
	<dl>
		{#each rows as [name, value] (name)}<dt class="dim">{name}</dt><dd>{value}</dd>{/each}
	</dl>
	<p class="dim">Round trip is network time only, not the delay you hear. Nothing here leaves your phone.</p>
</details>

<style>
	dl { display: grid; grid-template-columns: auto 1fr; gap: 0.4rem 1.25rem; margin-bottom: 0.75rem; }
	dd { overflow-wrap: anywhere; }
</style>
