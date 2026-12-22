import * as Sentry from '@sentry/sveltekit';
import {
	ConnectionQuality,
	DisconnectReason,
	LocalAudioTrack,
	Room,
	RoomEvent,
	Track,
	type RemoteTrack
} from 'livekit-client';
import { SvelteMap } from 'svelte/reactivity';
import { api, ApiError, message, type Invitation, type Lease, type RoomInfo } from './api.ts';
import { cue } from './cues.ts';
import { Enhancer } from './dsp.ts';

export type Connection = 'idle' | 'joining' | 'connected' | 'degraded' | 'reconnecting' | 'offline';
export type Mic = 'transmitting' | 'muted' | 'no-slot' | 'blocked' | 'interrupted' | 'disconnected';
export type Stats = { rttMs?: number; jitterMs: number; lossPct: number; concealedPct: number; upKbps: number; downKbps: number; totalMb: number };

const RENEW_LEASE_MS = 10_000; // the server drops a lease after 30 s
const REJOIN_ATTEMPTS = 12;

/** Owns the voice session. It lives outside the pages, so navigating never interrupts a ride. */
class Session {
	info = $state<RoomInfo>();
	invitation = $state<Invitation>();
	connection = $state<Connection>('idle');
	/** Set when the ride is over for this rider. */
	ended = $state('');
	error = $state('');

	muted = $state(false);
	pushToTalk = $state(false);
	talking = $state(false);
	interrupted = $state(false);
	micReady = $state(false);
	micLabel = $state('');
	dsp = $state<'standard' | 'enhanced' | 'fallback'>('standard');

	speaking = $state<string[]>([]);
	present = $state<string[]>([]);
	volumes = new SvelteMap<string, number>();
	playbackBlocked = $state(false);
	stats = $state<Stats>();
	mediaActions = $state<string[]>([]);
	wakeLock = $state(false);

	#allowed = $state(false);
	#room?: Room;
	#track?: LocalAudioTrack;
	#processorCtx?: AudioContext;
	#micQueue: Promise<unknown> = Promise.resolve();
	#rejoining = false;
	#timers: ReturnType<typeof setInterval>[] = [];
	#sentinel?: WakeLockSentinel;
	#counters?: { at: number; up: number; down: number };

	me = $derived(this.info?.members.find((m) => m.id === this.info?.memberId));
	isHost = $derived(this.me?.role === 'owner' || this.me?.role === 'moderator');
	lease = $derived(this.info?.leases.find((l) => l.memberId === this.info?.memberId));
	live = $derived(this.connection !== 'idle');
	online = $derived(this.connection === 'connected' || this.connection === 'degraded');
	mic = $derived.by<Mic>(() => {
		if (!this.online) return 'disconnected';
		if (this.interrupted) return 'interrupted';
		if (!this.#allowed) return this.info?.mode === 'moderated' && this.me?.canSpeak ? 'no-slot' : 'blocked';
		return this.muted || (this.pushToTalk && !this.talking) ? 'muted' : 'transmitting';
	});

	/** Loads a ride this device already belongs to. */
	async open(id: string) {
		if (this.info?.id !== id) {
			if (this.live) await this.leave();
			this.info = undefined;
		}
		this.ended = '';
		await this.refresh(id);
	}

	async refresh(id = this.info?.id) {
		if (!id) return;
		try {
			const info = await api<RoomInfo>('GET', `/rooms/${id}`);
			// Two refreshes may overlap. Never step back to an older state.
			if (this.info?.id !== id || info.revision >= this.info.revision) this.info = info;
			localStorage.setItem('lastRide', JSON.stringify({ id, title: info.title }));
		} catch (e) {
			if (!this.#endIfOver(e)) this.error = message(e);
		}
	}

	// Microphone

	/** Opens the microphone. Call it from a tap, because browsers require one. */
	async openMic(enhanced = this.dsp === 'enhanced') {
		const old = this.#track;
		// Enhanced mode does its own suppression, and running two in a row damages speech.
		const constraints = { echoCancellation: true, noiseSuppression: !enhanced, autoGainControl: !enhanced, channelCount: 1 };
		if (old) {
			if (this.#published()) await this.#room!.localParticipant.unpublishTrack(old);
			old.stop();
		}
		this.#track = undefined;
		this.micReady = false;
		const raw = (await navigator.mediaDevices.getUserMedia({ audio: constraints })).getAudioTracks()[0];
		const track = new LocalAudioTrack(raw, constraints, true, enhanced ? (this.#processorCtx ??= new AudioContext()) : undefined);
		track.source = Track.Source.Microphone;
		raw.addEventListener('ended', () => this.#track === track && this.#interrupt());
		raw.addEventListener('mute', () => this.#track === track && this.#interrupt());
		// The same microphone came back, for example after a phone call.
		raw.addEventListener('unmute', () => {
			if (this.#track === track && raw.readyState === 'live' && raw.label === this.micLabel) this.#micRestored();
		});
		this.dsp = 'standard';
		if (enhanced) {
			try {
				await track.setProcessor(new Enhancer(() => this.#track === track && this.#fallBack()));
				this.dsp = 'enhanced';
			} catch (e) {
				console.warn('enhanced mode unavailable', e);
				Sentry.logger.warn('enhanced mode unavailable', { error: String(e) });
				await this.#useBrowserProcessing(track);
			}
		}
		this.#track = track;
		this.micLabel = raw.label;
		this.micReady = true;
		this.#micRestored();
	}

	/** The audio other riders would receive, for the level meter. */
	outgoingTrack = () => this.#track?.getProcessor()?.processedTrack ?? this.#track?.mediaStreamTrack;

	async #useBrowserProcessing(track: LocalAudioTrack) {
		this.dsp = 'fallback';
		await track.stopProcessor().catch(() => {});
		await track.mediaStreamTrack.applyConstraints({ echoCancellation: true, noiseSuppression: true, autoGainControl: true }).catch(() => {});
	}

	#fallBack() {
		if (this.dsp === 'enhanced' && this.#track) void this.#useBrowserProcessing(this.#track);
	}

	#interrupt() {
		if (this.interrupted) return;
		this.interrupted = true;
		if (this.live) cue('micInterrupted');
		this.#applyMic();
	}

	#micRestored() {
		if (this.interrupted && this.live) cue('restored');
		this.interrupted = false;
		this.#applyMic();
	}

	/** If the headset disappears the browser may switch to the phone microphone, so stop until the rider confirms. */
	#devicesChanged = async () => {
		const id = this.#track?.mediaStreamTrack.getSettings().deviceId;
		const inputs = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === 'audioinput');
		if (id && !inputs.some((d) => d.deviceId === id)) this.#interrupt();
	};

	#published = () => this.#room?.localParticipant.getTrackPublication(Track.Source.Microphone);

	/** Makes the published track match the current state. Runs one at a time, so the last change wins. */
	#applyMic() {
		this.#micQueue = this.#micQueue
			.then(async () => {
				const track = this.#track;
				if (!track) return;
				const silent = this.interrupted || this.muted || (this.pushToTalk && !this.talking);
				await (silent ? track.mute() : track.unmute());
				if (this.online && this.#allowed && !this.#published()) {
					await this.#room!.localParticipant.publishTrack(track);
				}
				if ('setMicrophoneActive' in navigator.mediaSession) {
					await Promise.resolve(navigator.mediaSession.setMicrophoneActive(!silent)).catch(() => {});
				}
			})
			.catch((e) => {
				// Permission can be withdrawn while publishing, which the next permission event settles.
				if (this.#allowed && this.online) this.error = message(e);
			});
		return this.#micQueue;
	}

	setMuted(muted: boolean) {
		this.muted = muted;
		this.#applyMic();
	}

	setPushToTalk(on: boolean) {
		this.pushToTalk = on;
		this.talking = false;
		this.#applyMic();
	}

	async talk(on: boolean) {
		if (this.talking === on) return;
		this.talking = on;
		this.#applyMic();
		if (this.info?.mode !== 'moderated') return;
		if (on) await this.requestSlot();
		// Also covers a button released while the slot was still being requested.
		if (!this.talking) await this.releaseSlot();
	}

	async requestSlot() {
		this.error = '';
		try {
			const lease = await api<Lease>('POST', `/rooms/${this.info!.id}/speaker-leases`);
			this.info!.leases = [...this.info!.leases.filter((l) => l.memberId !== lease.memberId), lease];
		} catch (e) {
			this.error = message(e);
		}
	}

	async releaseSlot() {
		if (this.lease) await this.act('DELETE', `/speaker-leases/${this.lease.id}`);
	}

	/** Runs a room action and shows a failure to the rider. */
	async act<T>(method: string, path: string, body?: unknown): Promise<T | undefined> {
		this.error = '';
		try {
			const result = await api<T>(method, `/rooms/${this.info!.id}${path}`, body);
			await this.refresh();
			return result;
		} catch (e) {
			if (!this.#endIfOver(e)) this.error = message(e);
		}
	}

	// Connection

	async join() {
		this.error = '';
		this.connection = 'joining';
		this.#room ??= this.#createRoom();
		navigator.mediaDevices.addEventListener('devicechange', this.#devicesChanged);
		window.addEventListener('online', this.#resume);
		document.addEventListener('visibilitychange', this.#resume);
		this.#timers.forEach(clearInterval);
		this.#timers = [
			setInterval(() => this.lease && this.online && this.requestSlot(), RENEW_LEASE_MS),
			setInterval(() => this.online && this.#measure(), 2000)
		];
		try {
			await this.#connect();
		} catch (e) {
			if (this.#endIfOver(e)) return;
			this.error = message(e);
			this.connection = 'offline';
		}
	}

	/** Ends the voice session on this device. The rider stays a member and can rejoin. */
	async leave() {
		if (this.pushToTalk || this.lease) await this.releaseSlot();
		this.#stop();
	}

	#stop() {
		this.connection = 'idle';
		this.#timers.forEach(clearInterval);
		navigator.mediaDevices.removeEventListener('devicechange', this.#devicesChanged);
		window.removeEventListener('online', this.#resume);
		document.removeEventListener('visibilitychange', this.#resume);
		void this.#room?.disconnect();
		this.#track?.stop();
		this.#track = undefined;
		this.micReady = this.interrupted = this.talking = this.#allowed = false;
		this.present = this.speaking = [];
		this.stats = this.#counters = undefined;
		void this.setWakeLock(false);
		this.setMediaButtons(false);
	}

	#endIfOver(e: unknown) {
		if (!(e instanceof ApiError) || ![401, 404, 410].includes(e.status) || e.code === 'member_not_found') return false;
		this.#finish(e.status === 410 ? e.message : 'You are no longer part of this ride. Ask the host for a new invitation.');
		return true;
	}

	#finish(reason: string) {
		this.ended = reason;
		localStorage.removeItem('lastRide');
		this.#stop();
	}

	async #connect() {
		const { url, token } = await api<{ url: string; token: string }>('POST', `/rooms/${this.info!.id}/connection-token`);
		await this.#room!.connect(url, token);
		if (this.connection === 'idle') return void this.#room!.disconnect(); // the rider left meanwhile
		this.#connected();
		await this.#room!.startAudio().catch(() => {}); // playbackBlocked then offers a button
	}

	#connected() {
		this.connection = 'connected';
		this.#allowed = this.#room!.localParticipant.permissions?.canPublish ?? false;
		this.#updatePresence();
		this.#applyMic();
		void this.refresh();
	}

	async #rejoin() {
		if (this.#rejoining) return;
		this.#rejoining = true;
		this.connection = 'reconnecting';
		try {
			for (let i = 0; i < REJOIN_ATTEMPTS && this.live; i++) {
				try {
					await this.#connect();
					if (this.online) cue('restored');
					return;
				} catch (e) {
					if (this.#endIfOver(e)) return;
				}
				const wait = Math.min(15_000, 1000 * 2 ** i) * (0.5 + Math.random() / 2);
				await new Promise<void>((done) => {
					setTimeout(done, wait);
					window.addEventListener('online', () => done(), { once: true });
				});
			}
			if (this.live) this.connection = 'offline';
		} finally {
			this.#rejoining = false;
		}
	}

	rejoin = () => this.#rejoin();

	/** The network or the page came back after attempts had run out. */
	#resume = () => {
		if (document.visibilityState !== 'visible') return;
		if (this.connection === 'offline') void this.#rejoin();
		if (this.wakeLock) void this.setWakeLock(true); // the system releases it whenever the page is hidden
	};

	#createRoom() {
		const room = new Room({
			// The microphone must survive reconnects and permission changes without asking again.
			stopLocalTrackOnUnpublish: false,
			// Redundant audio (RED) would double the 45 kbit/s per stream the capacity plan is based on.
			publishDefaults: { audioPreset: { maxBitrate: 28_000 }, dtx: true, red: false, forceStereo: false }
		});
		const presence = () => this.#updatePresence();
		const lost = () => {
			if (!this.online) return;
			this.connection = 'reconnecting';
			cue('lost');
		};
		return room
			.on(RoomEvent.ParticipantConnected, () => {
				presence();
				void this.refresh();
			})
			.on(RoomEvent.ParticipantDisconnected, presence)
			.on(RoomEvent.RoomMetadataChanged, () => void this.refresh())
			.on(RoomEvent.ActiveSpeakersChanged, (speakers) => (this.speaking = speakers.map((s) => s.identity)))
			.on(RoomEvent.ParticipantPermissionsChanged, (_, participant) => {
				if (participant !== room.localParticipant) return;
				this.#allowed = participant.permissions?.canPublish ?? false;
				this.#applyMic();
			})
			.on(RoomEvent.LocalTrackUnpublished, () => this.#applyMic())
			.on(RoomEvent.TrackSubscribed, (track, _, participant) => {
				if (track.kind !== Track.Kind.Audio) return;
				document.body.append(track.attach());
				this.#applyVolume(track, this.volumes.get(participant.identity) ?? 1);
			})
			.on(RoomEvent.TrackUnsubscribed, (track) => track.detach().forEach((el) => el.remove()))
			.on(RoomEvent.AudioPlaybackStatusChanged, () => (this.playbackBlocked = !room.canPlaybackAudio))
			.on(RoomEvent.ConnectionQualityChanged, (quality, participant) => {
				if (participant !== room.localParticipant || !this.online) return;
				const poor = quality === ConnectionQuality.Poor || quality === ConnectionQuality.Lost;
				this.connection = poor ? 'degraded' : 'connected';
			})
			// Signaling fails first. Media can take another 20 s to time out, and nobody may be hearing the rider by then.
			.on(RoomEvent.SignalReconnecting, lost)
			.on(RoomEvent.Reconnecting, lost)
			.on(RoomEvent.Reconnected, () => {
				this.#connected();
				cue('restored');
			})
			.on(RoomEvent.Disconnected, (reason) => {
				if (!this.live || this.#rejoining || this.connection === 'joining') return;
				if (reason === DisconnectReason.DUPLICATE_IDENTITY) return this.#finish('This ride is now open in another tab or window.');
				if (this.online) cue('lost');
				// Asking for a new token also tells us if we were removed or the ride was closed.
				void this.#rejoin();
			});
	}

	#updatePresence() {
		const room = this.#room!;
		this.present = [room.localParticipant.identity, ...room.remoteParticipants.keys()];
	}

	// Playback

	unblockPlayback = () => this.#room?.startAudio();

	setVolume(memberId: string, volume: number) {
		this.volumes.set(memberId, volume);
		const track = this.#room?.remoteParticipants.get(memberId)?.getTrackPublication(Track.Source.Microphone)?.track;
		if (track) this.#applyVolume(track, volume);
	}

	#applyVolume(track: RemoteTrack | Track, volume: number) {
		track.attachedElements.forEach((el) => (el.volume = volume));
	}

	// Phone integration

	async setWakeLock(on: boolean) {
		this.wakeLock = on;
		try {
			if (!on) await this.#sentinel?.release();
			else this.#sentinel = await navigator.wakeLock.request('screen');
		} catch {
			this.wakeLock = false;
		}
	}

	/** Experimental: map headset and lock screen buttons to mute. */
	setMediaButtons(on: boolean) {
		const session = navigator.mediaSession;
		const handlers: Record<string, () => void> = {
			togglemicrophone: () => this.setMuted(!this.muted),
			play: () => this.setMuted(false),
			pause: () => this.setMuted(true)
		};
		session.metadata = on ? new MediaMetadata({ title: this.info?.title, artist: 'vyracom' }) : null;
		this.mediaActions = [];
		for (const [action, handler] of Object.entries(handlers)) {
			try {
				session.setActionHandler(action as MediaSessionAction, on ? handler : null);
				if (on) this.mediaActions.push(action);
			} catch {
				// This browser does not know the action.
			}
		}
	}

	// Measurements stay on the device. Nothing here is uploaded.

	async #measure() {
		const room = this.#room!;
		const remote = [...room.remoteParticipants.values()].flatMap((p) => p.getTrackPublications()).map((p) => p.track as RemoteTrack | undefined);
		const reports = await Promise.all([this.#track, ...remote].map((t) => t?.getRTCStatsReport().catch(() => undefined)));
		let up = 0, down = 0, received = 0, lost = 0, concealed = 0, samples = 0, jitter = 0;
		let rtt: number | undefined;
		for (const s of reports.flatMap((r) => (r ? [...r.values()] : []))) {
			if (s.type === 'outbound-rtp') up += s.bytesSent;
			if (s.type === 'candidate-pair' && s.nominated) rtt = s.currentRoundTripTime ?? rtt;
			if (s.type !== 'inbound-rtp') continue;
			down += s.bytesReceived;
			received += s.packetsReceived;
			lost += s.packetsLost;
			concealed += s.concealedSamples ?? 0;
			samples += s.totalSamplesReceived ?? 0;
			jitter = Math.max(jitter, s.jitter);
		}
		const now = performance.now();
		const last = this.#counters ?? { at: now, up, down };
		// Counters restart when a track is republished, so a negative rate means zero.
		const kbps = (a: number, b: number) => (now > last.at ? Math.max(0, Math.round(((a - b) * 8) / (now - last.at))) : 0);
		this.#counters = { at: now, up, down };
		const pct = (part: number, whole: number) => (whole ? Math.round((1000 * part) / whole) / 10 : 0);
		this.stats = {
			rttMs: rtt === undefined ? undefined : Math.round(rtt * 1000),
			jitterMs: Math.round(jitter * 1000),
			lossPct: pct(lost, received + lost),
			concealedPct: pct(concealed, samples),
			upKbps: kbps(up, last.up),
			downKbps: kbps(down, last.down),
			totalMb: Math.round((up + down) / 1e5) / 10
		};
	}
}

export const session = new Session();
