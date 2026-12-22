<script lang="ts">
	import { renderSVG } from 'uqr';
	import { inviteLink, type Invitation, type Mode, type Role } from './api.ts';
	import { session } from './session.svelte.ts';

	const info = $derived(session.info!);
	const owner = $derived(session.me?.role === 'owner');
	const link = $derived(session.invitation && inviteLink(session.invitation.token));
	const manageable = $derived(
		info.members.filter((m) => m.id !== info.memberId && m.role !== 'owner' && (owner || m.role !== 'moderator'))
	);
	let copied = $state(false);

	const time = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });

	async function newInvitation() {
		if (session.invitation && !confirm('The current link and code will stop working. Continue?')) return;
		session.invitation = (await session.act<Invitation>('POST', '/invitations')) ?? session.invitation;
	}

	async function share() {
		if (navigator.share) return navigator.share({ title: info.title, url: link }).catch(() => {});
		await navigator.clipboard.writeText(link!);
		copied = true;
		setTimeout(() => (copied = false), 2000);
	}

	const remove = (id: string, name: string) => confirm(`Remove ${name} from the ride?`) && session.act('DELETE', `/members/${id}`);
	const end = () => confirm('End the ride for everyone?') && session.act('DELETE', '');
</script>

<details open={info.members.length === 1}>
	<summary>Invite riders</summary>
	<div class="stack">
		{#if session.invitation && link}
			<!-- eslint-disable-next-line svelte/no-at-html-tags -- generated locally from our own link -->
			<div class="qr" role="img" aria-label="QR code with the invitation link">{@html renderSVG(link)}</div>
			<p>
				Code <strong class="code">{session.invitation.code.slice(0, 4)} {session.invitation.code.slice(4)}</strong><br />
				<span class="dim">Code works until {time(session.invitation.codeExpiresAt)}, the link until {time(session.invitation.expiresAt)}.</span>
			</p>
			<button class="primary" onclick={share}>{copied ? 'Link copied' : 'Share link'}</button>
			<button onclick={newInvitation}>Replace invitation</button>
		{:else}
			<p class="dim">For safety, an invitation is shown only on the device that made it. A new one replaces any earlier link and code.</p>
			<button class="primary" onclick={newInvitation}>New invitation</button>
		{/if}
	</div>
</details>

<details>
	<summary>Host controls</summary>
	<div class="stack">
		<label>
			Who can talk
			<select value={info.mode} onchange={(e) => session.act('PATCH', '/policy', { mode: e.currentTarget.value as Mode })}>
				<option value="open">Everyone, up to 20 riders</option>
				<option value="moderated">Four at a time, up to 100 riders</option>
				<option value="announcement">Leaders only, up to 100 riders</option>
			</select>
		</label>
		<label class="check">
			<input type="checkbox" checked={info.locked} onchange={(e) => session.act('PATCH', '/policy', { locked: e.currentTarget.checked })} />
			Lock the ride so nobody else can join
		</label>
		{#each manageable as member (member.id)}
			<fieldset class="stack">
				<legend>{member.displayName}</legend>
				{#if owner}
					<label>
						Role
						<select value={member.role} onchange={(e) => session.act('PATCH', `/members/${member.id}`, { role: e.currentTarget.value as Role })}>
							<option value="rider">Rider</option>
							<option value="leader">Leader, has speaking priority</option>
							<option value="moderator">Moderator, can manage riders</option>
						</select>
					</label>
				{/if}
				<div class="row">
					<button onclick={() => session.act('PATCH', `/members/${member.id}`, { canSpeak: !member.canSpeak })}>
						{member.canSpeak ? 'Set to listen only' : 'Allow to speak'}
					</button>
					<button class="danger" onclick={() => remove(member.id, member.displayName)}>Remove</button>
				</div>
			</fieldset>
		{/each}
		{#if owner}<button class="danger" onclick={end}>End ride for everyone</button>{/if}
	</div>
</details>

<style>
	.qr { background: #fff; padding: 0.75rem; border-radius: 0.5rem; max-width: 18rem; }
	.qr :global(svg) { display: block; width: 100%; height: auto; }
	.code { font: 700 1.6rem/1.3 ui-monospace, monospace; letter-spacing: 0.06em; }
	fieldset { border: 1px solid var(--line); border-radius: 0.5rem; margin: 0; padding: 0.75rem 1rem 1rem; }
	legend { font-weight: 600; overflow-wrap: anywhere; }
</style>
