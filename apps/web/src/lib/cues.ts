// Short tones that a rider can tell apart without looking at the phone.
const tones = {
	test: [523, 659, 784],
	lost: [440, 294],
	restored: [440, 659],
	micInterrupted: [330, 330, 330]
};

let ctx: AudioContext | undefined;

export function cue(name: keyof typeof tones) {
	ctx ??= new AudioContext();
	void ctx.resume();
	tones[name].forEach((frequency, i) => {
		const start = ctx!.currentTime + i * 0.18;
		const osc = new OscillatorNode(ctx!, { frequency });
		const gain = new GainNode(ctx!, { gain: 0 });
		gain.gain.setValueAtTime(0, start);
		gain.gain.linearRampToValueAtTime(0.2, start + 0.02);
		gain.gain.linearRampToValueAtTime(0, start + 0.15);
		osc.connect(gain).connect(ctx!.destination);
		osc.start(start);
		osc.stop(start + 0.16);
	});
}
