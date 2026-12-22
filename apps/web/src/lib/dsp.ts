import { loadRnnoise, RnnoiseWorkletNode } from '@sapphi-red/web-noise-suppressor';
import workletUrl from '@sapphi-red/web-noise-suppressor/rnnoiseWorklet.js?url';
import wasmUrl from '@sapphi-red/web-noise-suppressor/rnnoise.wasm?url';
import simdUrl from '@sapphi-red/web-noise-suppressor/rnnoise_simd.wasm?url';
import type { AudioProcessorOptions, Track, TrackProcessor } from 'livekit-client';

/** Enhanced mode: high-pass filter, RNNoise in an AudioWorklet, then gentle level control. */
export class Enhancer implements TrackProcessor<Track.Kind.Audio, AudioProcessorOptions> {
	name = 'vyracom-rnnoise';
	processedTrack?: MediaStreamTrack;
	#ctx?: AudioContext;
	#rnnoise?: RnnoiseWorkletNode;
	#onfail: () => void;

	/** onfail runs if processing stops after it had started. */
	constructor(onfail: () => void) {
		this.#onfail = onfail;
	}

	init = async ({ track }: { track: MediaStreamTrack }) => {
		// RNNoise only works at 48 kHz. The browser resamples the microphone to the context rate.
		const ctx = (this.#ctx = new AudioContext({ sampleRate: 48_000, latencyHint: 'interactive' }));
		const [wasmBinary] = await Promise.all([loadRnnoise({ url: wasmUrl, simdUrl }), ctx.audioWorklet.addModule(workletUrl)]);
		const rnnoise = (this.#rnnoise = new RnnoiseWorkletNode(ctx, { maxChannels: 1, wasmBinary }));
		const output = new MediaStreamAudioDestinationNode(ctx, { channelCount: 1 });
		ctx
			.createMediaStreamSource(new MediaStream([track]))
			.connect(new BiquadFilterNode(ctx, { type: 'highpass', frequency: 120 }))
			.connect(rnnoise)
			.connect(new DynamicsCompressorNode(ctx, { threshold: -20, ratio: 3, attack: 0.005, release: 0.2 }))
			.connect(output);
		await ctx.resume();
		rnnoise.onprocessorerror = this.#onfail;
		ctx.onstatechange = () => ctx.state !== 'running' && this.#onfail();
		this.processedTrack = output.stream.getAudioTracks()[0];
	};

	restart = async (options: { track: MediaStreamTrack }) => {
		await this.destroy();
		await this.init(options);
	};

	destroy = async () => {
		const ctx = this.#ctx;
		if (!ctx) return;
		this.#ctx = undefined;
		ctx.onstatechange = null;
		this.#rnnoise?.destroy();
		this.processedTrack?.stop();
		await ctx.close();
	};
}
