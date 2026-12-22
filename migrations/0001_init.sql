create table rooms (
    id               uuid primary key default gen_random_uuid(),
    media_name       text not null unique,
    owner_member_id  uuid not null,
    title            text not null,
    mode             text not null check (mode in ('open', 'moderated', 'announcement')),
    max_participants int not null check (max_participants between 2 and 100),
    locked           boolean not null default false,
    status           text not null default 'active' check (status in ('active', 'closed')),
    revision         bigint not null default 1,
    created_at       timestamptz not null default now(),
    expires_at       timestamptz not null,
    closed_at        timestamptz,
    check (mode <> 'open' or max_participants <= 20)
);
create index rooms_active on rooms (expires_at) where status = 'active';

create table members (
    id                 uuid primary key default gen_random_uuid(),
    room_id            uuid not null references rooms on delete cascade,
    display_name       text not null,
    role               text not null check (role in ('owner', 'moderator', 'leader', 'rider')),
    can_speak          boolean not null default true,
    status             text not null default 'active' check (status in ('active', 'revoked')),
    idempotency_digest bytea unique,
    joined_at          timestamptz not null default now(),
    revoked_at         timestamptz,
    unique (room_id, id)
);
create index members_room on members (room_id) where status = 'active';
create unique index members_one_owner on members (room_id) where role = 'owner';

-- Rooms and owners reference each other, so check the owner at commit.
alter table rooms add foreign key (id, owner_member_id) references members (room_id, id)
    deferrable initially deferred;

create table guest_sessions (
    id         uuid primary key default gen_random_uuid(),
    member_id  uuid not null references members on delete cascade,
    digest     bytea not null unique,
    expires_at timestamptz not null,
    revoked_at timestamptz
);
create index guest_sessions_member on guest_sessions (member_id);

create table invitations (
    id              uuid primary key default gen_random_uuid(),
    room_id         uuid not null references rooms on delete cascade,
    token_digest    bytea not null unique,
    code_digest     bytea not null unique,
    expires_at      timestamptz not null,
    code_expires_at timestamptz not null,
    revoked_at      timestamptz
);
create unique index invitations_one_live on invitations (room_id) where revoked_at is null;

create table speaker_leases (
    id         uuid primary key default gen_random_uuid(),
    room_id    uuid not null references rooms on delete cascade,
    member_id  uuid not null unique,
    granted_at timestamptz not null default now(),
    expires_at timestamptz not null,
    foreign key (room_id, member_id) references members (room_id, id) on delete cascade
);
create index speaker_leases_room on speaker_leases (room_id);

create table audit_events (
    id              bigint generated always as identity primary key,
    room_id         uuid not null references rooms on delete cascade,
    actor_member_id uuid,
    event_type      text not null,
    metadata        jsonb not null default '{}',
    created_at      timestamptz not null default now()
);
create index audit_events_room on audit_events (room_id);
