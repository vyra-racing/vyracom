<script lang="ts">
	import { goto } from '$app/navigation';
	import { onMount } from 'svelte';
	import { api, message, parseInvitation, type Joined, type Mode } from '#lib/api.ts';
	import { session } from '#lib/session.svelte.ts';

	let name = $state(localStorage.getItem('displayName') ?? '');
	let invitation = $state('');
	let title = $state('');
	let mode = $state<Mode>('open');
	let invited = $state(false);
	let busy = $state(false);
	let error = $state('');
	const last: { id: string; title: string } | null = JSON.parse(localStorage.getItem('lastRide') ?? 'null');

	function readLink() {
		if (!location.hash.startsWith('#i=')) return;
		invitation = parseInvitation(location.hash);
		invited = true;
		// Keep the secret out of the address bar, history and screenshots.
		history.replaceState(history.state, '', '/');
	}

	onMount(async () => {
		readLink();
		// A new version waits until nobody on this device is riding or joining.
		const waiting = (await navigator.serviceWorker?.getRegistration())?.waiting;
		if (waiting && !invited && !session.live) {
			navigator.serviceWorker.addEventListener('controllerchange', () => location.reload(), { once: true });
			waiting.postMessage('activate');
		}
	});

	async function enter(path: string, body: object) {
		busy = true;
		error = '';
		localStorage.setItem('displayName', name);
		try {
			const joined = await api<Joined>('POST', path, { ...body, displayName: name });
			session.invitation = joined.invitation;
			await goto(`/ride/${joined.roomId}`);
		} catch (e) {
			error = message(e);
		}
		busy = false;
	}

	const join = (e: Event) => {
		e.preventDefault();
		void enter('/invitations/redeem', { invitation: parseInvitation(invitation) });
	};
	const create = (e: Event) => {
		e.preventDefault();
		void enter('/rooms', { title, mode });
	};
</script>

<svelte:head><title>vyracom</title></svelte:head>
<svelte:window onhashchange={readLink} />

<header class="stack">
	<h1>vyracom</h1>
	<p class="dim">Talk with your group on any Bluetooth headset. Set up before you ride off.</p>
</header>

{#if session.live && session.info}
	<a class="button" href="/ride/{session.info.id}">Back to {session.info.title}</a>
{:else if last && !invited}
	<a class="button" href="/ride/{last.id}">Rejoin {last.title}</a>
{/if}

{#if error}<p class="error" role="alert">{error}</p>{/if}

<label>Your name <input bind:value={name} maxlength="32" autocomplete="nickname" /></label>

<form class="panel stack" onsubmit={join}>
	<h2>{invited ? 'You are invited to a ride' : 'Join a ride'}</h2>
	{#if !invited}
		<label>Invitation code or link <input bind:value={invitation} autocapitalize="characters" autocomplete="off" spellcheck="false" /></label>
	{/if}
	<button class="primary" disabled={busy || !name.trim() || !invitation.trim()}>Join ride</button>
</form>

{#if !invited}
	<form class="panel stack" onsubmit={create}>
		<h2>Create a ride</h2>
		<label>Ride name <input bind:value={title} maxlength="60" autocomplete="off" /></label>
		<label>
			Who can talk
			<select bind:value={mode}>
				<option value="open">Everyone, up to 20 riders</option>
				<option value="moderated">Four at a time, up to 100 riders</option>
				<option value="announcement">Leaders only, up to 100 riders</option>
			</select>
		</label>
		<button class="primary" disabled={busy || !name.trim() || !title.trim()}>Create ride</button>
	</form>
{/if}

<p class="dim">Needs mobile data. Not a safety device: do not rely on it in an emergency.</p>
