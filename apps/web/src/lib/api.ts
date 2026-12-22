export type Mode = 'open' | 'moderated' | 'announcement';
export type Role = 'owner' | 'moderator' | 'leader' | 'rider';
export type Member = { id: string; displayName: string; role: Role; canSpeak: boolean };
export type Lease = { id: string; memberId: string; expiresAt: string };
export type Invitation = { token: string; code: string; expiresAt: string; codeExpiresAt: string };
export type Joined = { roomId: string; memberId: string; invitation?: Invitation };
export type RoomInfo = {
	id: string;
	title: string;
	mode: Mode;
	maxParticipants: number;
	locked: boolean;
	revision: number;
	expiresAt: string;
	memberId: string;
	members: Member[];
	leases: Lease[];
	speakerSlots: number;
};

export class ApiError extends Error {
	status: number;
	code: string;
	constructor(status: number, code: string, message: string) {
		super(message);
		this.status = status;
		this.code = code;
	}
}

/** Calls the control plane. A request that never got an answer is repeated once with the same idempotency key. */
export async function api<T = void>(method: string, path: string, body?: unknown): Promise<T> {
	const init: RequestInit = {
		method,
		headers: { 'Content-Type': 'application/json', 'Idempotency-Key': crypto.randomUUID() },
		body: body === undefined ? undefined : JSON.stringify(body)
	};
	const send = () => fetch('/v1' + path, { ...init, signal: AbortSignal.timeout(10_000) });
	let res: Response;
	try {
		res = await send().catch(send);
	} catch {
		throw new ApiError(0, 'offline', 'No connection to the server. Check your signal and try again.');
	}
	if (res.status === 204) return undefined as T;
	const data = await res.json().catch(() => null);
	if (!res.ok || data === null) {
		throw new ApiError(res.status, data?.error?.code ?? 'internal', data?.error?.message ?? 'Something went wrong. Try again.');
	}
	return data;
}

export const inviteLink = (token: string) => `${location.origin}/#i=${token}`;

/** Accepts a pasted invitation link, its fragment, or a typed code. */
export const parseInvitation = (text: string) => text.match(/#i=(\w+)/)?.[1] ?? text.trim();

export const message = (e: unknown) => (e instanceof Error ? e.message : String(e));
