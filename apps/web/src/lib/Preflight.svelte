<script lang="ts">
	import { cue } from './cues.ts';
	import { session } from './session.svelte.ts';

	let enhanced = $state(false);
	let busy = $state(false);
	let error = $state('');
	let level = $state(0);

	async function openMic() {
		busy = true;
		error = '';
		try {
			await session.openMic(enhanced);
		} catch (e) {
			const name = e instanceof Error ? e.name : '';
			error =
				name === 'NotAllowedError'
					? 'Microphone access is blocked. Allow it for this site in your browser settings, then try again.'
					: name === 'NotFoundError'
						? 'No microphone found. Connect your headset in the phone’s Bluetooth settings.'
						: 'The microphone could not be opened. Close other apps that use it, then try again.';
		}
		busy = false;
	}

	$effect(() => {
		const track = session.micReady && session.outgoingTrack();
		if (!track) return;
		const ctx = new AudioContext();
		const analyser = new AnalyserNode(ctx, { fftSize: 1024 });
		ctx.createMediaStreamSource(new MediaStream([track])).connect(analyser);
		const samples = new Float32Array(analyser.fftSize);
		const timer = setInterval(() => {
			analyser.getFloatTimeDomainData(samples);
			level = Math.min(1, Math.sqrt(samples.reduce((sum, x) => sum + x * x, 0) / samples.length) * 6);
		}, 80);
		return () => {
			clearInterval(timer);
			void ctx.close();
		};
	});
</script>

<p class="dim">Connect your headset in the phone’s Bluetooth settings first, then check it here.</p>

<section class="panel stack">
	<h2>Microphone</h2>
	<label class="check">
		<input type="checkbox" bind:checked={enhanced} disabled={busy} onchange={() => session.micReady && openMic()} />
		Reduce wind and engine noise (uses more battery)
	</label>
	{#if session.micReady}
		<p>Using {session.micLabel || 'the default microphone'}. Speak: the bar should move.</p>
		<meter min="0" max="1" value={level} aria-label="Microphone level"></meter>
		{#if session.dsp === 'fallback'}
			<p class="error">Extra noise reduction does not work on this phone. The browser’s own is used instead.</p>
		{/if}
	{:else}
		<button class="primary" onclick={openMic} disabled={busy}>{busy ? 'Opening…' : 'Allow microphone'}</button>
	{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
</section>

<section class="panel stack">
	<h2>Headset sound</h2>
	<p>You should hear three tones in your helmet.</p>
	<button onclick={() => cue('test')}>Play test sound</button>
</section>

<button class="primary" disabled={!session.micReady || busy} onclick={() => session.join()}>Start talking</button>
<button disabled={busy} onclick={() => session.join()}>Join without a microphone</button>

<style>
	meter { width: 100%; height: 1.5rem; }
</style>
