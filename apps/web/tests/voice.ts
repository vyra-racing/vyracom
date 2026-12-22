import { writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

/** Writes ten seconds of speech-like sound. Chrome's own fake microphone only beeps once a second. */
export function voiceFile() {
	const rate = 48_000;
	const wav = Buffer.alloc(44 + rate * 10 * 2);
	wav.write('RIFF', 0);
	wav.writeUInt32LE(wav.length - 8, 4);
	wav.write('WAVEfmt ', 8);
	wav.writeUInt32LE(16, 16);
	wav.writeUInt16LE(1, 20); // PCM
	wav.writeUInt16LE(1, 22); // mono
	wav.writeUInt32LE(rate, 24);
	wav.writeUInt32LE(rate * 2, 28);
	wav.writeUInt16LE(2, 32);
	wav.writeUInt16LE(16, 34);
	wav.write('data', 36);
	wav.writeUInt32LE(wav.length - 44, 40);
	let phase = 0;
	for (let i = 0; i < rate * 10; i++) {
		const t = i / rate;
		phase += (2 * Math.PI * (130 + 25 * Math.sin(5 * t) + 15 * Math.sin(1.7 * t))) / rate;
		const formant = 5 + 3 * Math.sin(9 * t); // the vowel keeps changing
		let x = 0;
		for (let h = 1; h <= 20; h++) x += Math.sin(phase * h) * Math.exp(-((h - formant) ** 2) / 8);
		const syllable = 0.15 + 0.85 * Math.abs(Math.sin(2 * Math.PI * 2 * t));
		wav.writeInt16LE(Math.round(6000 * x * syllable * 0.5), 44 + i * 2);
	}
	const path = join(tmpdir(), 'vyracom-voice.wav');
	writeFileSync(path, wav);
	return path;
}
