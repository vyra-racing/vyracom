<script lang="ts">
	import { page } from '$app/state';
	import { onMount } from 'svelte';
	import Diagnostics from '#lib/Diagnostics.svelte';
	import HostControls from '#lib/HostControls.svelte';
	import Preflight from '#lib/Preflight.svelte';
	import { session, type Connection, type Mic } from '#lib/session.svelte.ts';

	onMount(() => void session.open(page.params.id!));

	const connections: Record<Connection, string> = {
		idle: 'Not connected',
		joining: 'Joining…',
		connected: 'Connected',
		degraded: 'Weak connection',
		reconnecting: 'Reconnecting…',
		offline: 'Offline'
	};
	const mics: Record<Mic, [string, string]> = {
		transmitting: ['Mic is live', 'Tap to mute'],
		muted: ['You are muted', 'Tap to unmute'],
		'no-slot': ['Listening', 'Tap to ask for a speaking slot'],
		blocked: ['Listen only', 'Set by the host'],
		interrupted: ['Mic interrupted', 'Check your headset, then tap to resume'],
		disconnected: ['Nobody can hear you', '']
	};
	const roles = { owner: 'Host', moderator: 'Moderator', leader: 'Leader', rider: '' };

	const held = $derived(session.pushToTalk && ['transmitting', 'muted', 'no-slot'].includes(session.mic));
	const label = $derived.by(() => {
		if (!held) return mics[session.mic];
		if (session.mic === 'transmitting') return ['Mic is live', 'Release to stop'];
		return ['Push to talk', session.talking ? 'Asking for a slot…' : 'Hold to speak'];
	});

	function tap() {
		if (held) return;
		if (session.mic === 'interrupted') void session.openMic().catch((e) => (session.error = e.message));
		else if (session.mic === 'no-slot') void session.requestSlot();
		else session.setMuted(!session.muted);
	}
	const isTalkKey = (e: KeyboardEvent) => held && (e.key === ' ' || e.key === 'Enter');
</script>

<svelte:head><title>{session.info?.title ?? 'Ride'} · vyracom</title></svelte:head>

{#if session.ended}
	<h1>Ride over</h1>
	<p>{session.ended}</p>
	<a class="button" href="/">Back to start</a>
{:else if !session.info}
	<p role="status">{session.error || 'Loading ride…'}</p>
	{#if session.error}<a class="button" href="/">Back to start</a>{/if}
{:else if !session.live}
	<h1>{session.info.title}</h1>
	<Preflight />
{:else}
	<header class="row spread">
		<h1>{session.info.title}</h1>
		<p class="connection {session.connection}" role="status">{connections[session.connection]}</p>
	</header>

	{#if session.error}<p class="error" role="alert">{session.error}</p>{/if}
	{#if session.playbackBlocked}
		<button class="primary" onclick={session.unblockPlayback}>Tap to hear the other riders</button>
	{/if}

	{#if session.connection === 'offline'}
		<button class="mic interrupted" onclick={session.rejoin}><strong>Offline</strong><span>Tap to rejoin</span></button>
	{:else}
		<button
			class="mic {session.mic}"
			disabled={session.mic === 'blocked' || session.mic === 'disconnected'}
			onclick={tap}
			onpointerdown={(e) => {
				if (!held) return;
				e.currentTarget.setPointerCapture(e.pointerId);
				void session.talk(true);
			}}
			onpointerup={() => held && session.talk(false)}
			onpointercancel={() => held && session.talk(false)}
			onkeydown={(e) => isTalkKey(e) && !e.repeat && session.talk(true)}
			onkeyup={(e) => isTalkKey(e) && session.talk(false)}
			onblur={() => session.talk(false)}
			oncontextmenu={(e) => e.preventDefault()}
		>
			<strong>{label[0]}</strong><span>{label[1]}</span>
		</button>
	{/if}
	{#if session.info.mode === 'moderated'}
		<div class="row spread">
			<p>{session.info.leases.length} of {session.info.speakerSlots} speaking slots in use</p>
			{#if session.lease && !session.pushToTalk}<button onclick={() => session.releaseSlot()}>Give up slot</button>{/if}
		</div>
	{/if}

	<section class="stack" aria-labelledby="riders">
		<h2 id="riders">Riders, {session.present.length} connected</h2>
		<ul>
			{#each session.info.members as member (member.id)}
				{const here = $derived(session.present.includes(member.id))}
				{const speaking = $derived(session.speaking.includes(member.id))}
				<li class={{ away: !here }}>
					<span class="name">{member.displayName}{member.id === session.info.memberId ? ' (you)' : ''}</span>
					<span class="dim">{roles[member.role]}</span>
					<span class={['state', { speaking }]}>
						{speaking ? 'Speaking' : !here ? 'Away' : member.canSpeak ? '' : 'Listen only'}
					</span>
				</li>
			{/each}
		</ul>
	</section>

	{#if session.isHost}<HostControls />{/if}

	<details>
		<summary>Audio settings</summary>
		<div class="stack">
			<label class="check">
				<input type="checkbox" checked={session.pushToTalk} onchange={(e) => session.setPushToTalk(e.currentTarget.checked)} />
				Push to talk
			</label>
			<label class="check">
				<input type="checkbox" checked={session.wakeLock} onchange={(e) => session.setWakeLock(e.currentTarget.checked)} />
				Keep the screen on
			</label>
			<label class="check">
				<input
					type="checkbox"
					checked={session.mediaActions.length > 0}
					onchange={(e) => session.setMediaButtons(e.currentTarget.checked)}
				/>
				Mute with headset buttons (experimental)
			</label>
			{#each session.info.members.filter((m) => m.id !== session.info?.memberId) as member (member.id)}
				<label>
					{member.displayName} volume
					<input
						type="range"
						min="0"
						max="1"
						step="0.05"
						value={session.volumes.get(member.id) ?? 1}
						oninput={(e) => session.setVolume(member.id, e.currentTarget.valueAsNumber)}
					/>
				</label>
			{/each}
		</div>
	</details>
	<Diagnostics />

	<button class="danger" onclick={() => session.leave()}>Leave ride</button>
{/if}

<style>
	.connection { padding: 0.25rem 0.75rem; border: 2px solid var(--line); border-radius: 0.5rem; font-weight: 600; }
	.degraded, .reconnecting, .offline { border-style: dashed; border-color: var(--alert); }
	.mic {
		flex-direction: column;
		gap: 0.4rem;
		min-height: 15rem;
		border-width: 4px;
		border-radius: 1rem;
		user-select: none;
		-webkit-user-select: none;
		-webkit-touch-callout: none;
	}
	.mic strong { font-size: 2rem; line-height: 1.1; }
	.mic:disabled { opacity: 1; }
	.transmitting { background: var(--signal); border-color: var(--signal); color: var(--on-signal); }
	.muted { border-color: var(--text); }
	.blocked, .no-slot { border-style: dashed; }
	.interrupted { border-style: double; border-width: 10px; border-color: var(--alert); }
	ul { list-style: none; padding: 0; }
	li {
		display: grid;
		grid-template-columns: 1fr auto 6rem;
		gap: 0.75rem;
		align-items: center;
		min-height: 3rem;
		border-top: 1px solid var(--line);
	}
	.name { overflow-wrap: anywhere; font-weight: 600; }
	.away .name { font-weight: 400; color: var(--dim); }
	.state { text-align: right; }
	.speaking { font-weight: 700; color: var(--signal); }
</style>
