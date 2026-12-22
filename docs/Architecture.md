# Universal Motorcycle Intercom — Architecture and Design

**Status:** Proposed architecture / proof of concept  
**Revision:** 0.1  
**Date:** 2026-12-22  
**Scope:** Browser-based, multi-brand, real-time group voice communication for motorcycle riders.

## 1. Product vision

Build a universal internet-based intercom that enables riders using different helmet communication systems to talk in the same group. Each rider connects their existing Bluetooth headset to their own smartphone and joins a shared voice session through a web application.

The application should work from a link or QR code, with optional installation as a Progressive Web App (PWA). All software updates are delivered from the web deployment. No App Store or Google Play distribution, proprietary headset integrations or dedicated hardware are required for the initial product.

The primary experience is hands-free, full-duplex group communication during a ride. The phone should remain in the rider's pocket whenever the platform supports continuous microphone capture and playback while locked.

**Critical feasibility condition:** Reliable locked-screen operation on supported phones, especially iPhones, must be demonstrated on physical devices before this product is presented as a replacement for conventional motorcycle intercoms. Browser and operating-system restrictions can interrupt capture, playback, custom audio processing or reconnection.

## 2. Scope and requirements

### 2.1 Functional requirements

- Create a temporary voice room and join through a shareable link, QR code or short invitation code.
- Support guest riders without mandatory account registration.
- Use the existing helmet microphone and speakers through the phone's Bluetooth audio connection.
- Support natural, hands-free, full-duplex conversation, microphone muting and push-to-talk where practical.
- Provide local speech enhancement, wind and engine noise reduction, echo cancellation and voice activity detection.
- Recover from cellular network changes, temporary coverage loss and Bluetooth reconnection where the operating system permits it.
- Offer room ownership, moderation, leader announcements and participant presence.
- Provide large, accessible controls and clear microphone, audio and connection states.
- Deliver centralized application updates without requiring a store submission.

### 2.2 Non-goals

- Offline communications or direct phone-to-phone Bluetooth mesh networking.
- Bridging proprietary Cardo DMC, Sena Mesh or other headset mesh protocols.
- Transmitting audio through a rider's proprietary intercom mesh to unconnected riders.
- Simultaneous proprietary mesh, music, navigation or telephone audio across every headset model.
- Native lock-screen widgets, background services or guaranteed system-level headset button mappings.
- Video calling, recording, location tracking or emergency calling in the initial release.

### 2.3 Initial engineering targets

| Metric | Proposed target |
|---|---|
| Small group capacity | 20 connected riders, open conversation |
| Large group capacity | 100 connected riders, up to 4 authorized simultaneous publishers in moderated mode |
| Mouth-to-ear latency | p50 below 180 ms, p95 below 350 ms on a healthy regional mobile connection |
| Voice codec | Mono Opus, initially 24–32 kbit/s target payload bitrate |
| Recovery after usable connectivity returns | p95 within 10 seconds, provided the browser remains able to execute and capture audio |
| Locked-screen operation | Continuous two-way audio for at least 60 minutes per supported device and browser combination |
| Audio enhancement | Demonstrable improvement in speech intelligibility at representative riding speeds |
| Release compatibility | Explicitly tested phone, operating-system, browser and headset combinations |

These are design and acceptance targets. They are subject to field testing, mobile OS restrictions and infrastructure benchmarking. The service must not be marketed as safety-critical communications.

## 3. Technology stack

| Layer | Technology | Rationale |
|---|---|---|
| Web client | SvelteKit, TypeScript, Vite | Lightweight responsive interface and browser-native APIs |
| PWA | Web App Manifest, Service Worker, Cache Storage | Optional installation, asset caching and web updates |
| Real-time client | LiveKit JavaScript SDK | WebRTC signaling, tracks, rooms and reconnect lifecycle |
| Business API | Go, standard library HTTP or chi | Efficient concurrent API, authorization and session management |
| Media infrastructure | Self-hosted LiveKit SFU | Established WebRTC routing without developing a custom media server |
| Audio enhancement | RNNoise (C compiled to WebAssembly), AudioWorklet | Optional on-device low-latency noise reduction |
| Audio codec | Opus over WebRTC | Speech-oriented, adaptive real-time transport |
| NAT traversal | LiveKit embedded TURN/STUN, optional coturn | Connectivity through restrictive cellular networks and firewalls |
| Persistent storage | PostgreSQL | Room configuration, memberships and audit events |
| Distributed state | Redis | LiveKit multi-node coordination and optional application leases/rate limits |
| Edge | Caddy or equivalent TLS reverse proxy | HTTPS delivery and WSS signaling |
| Observability | OpenTelemetry, Prometheus and Grafana | Latency, reliability, capacity and operational visibility |
| Deployment | Containers on Linux; Kubernetes when justified | Reproducible releases and later horizontal scaling |

Use PostgreSQL from the beginning. Redis may be omitted from a single-node prototype if application features do not require it. Enable Redis for a distributed LiveKit installation.

## 4. System architecture

Separate the control plane (room creation, authorization and policy) from the media plane (real-time voice). The Go service is never in the audio packet path.

```mermaid
flowchart TD
    HA["Helmet A · Bluetooth"] <-->|Audio| PA["Phone A · Web app"]
    HB["Helmet B · Bluetooth"] <-->|Audio| PB["Phone B · Web app"]
    PA <-->|WebRTC| SFU["LiveKit SFU"]
    PB <-->|WebRTC| SFU
    PA <-->|HTTPS| API["Go API"]
    PB <-->|HTTPS| API
    API -->|Room administration| SFU
    API --> DB[(PostgreSQL)]
    API --> R[(Redis)]
    SFU --> R
    PA -.->|Fallback ICE relay| TURN["TURN server"]
    PB -.->|Fallback ICE relay| TURN
    TURN <-->|Relayed media| SFU
```

### 4.1 Bluetooth integration

The headset is paired through the smartphone's operating-system Bluetooth settings. The browser requests microphone access through `navigator.mediaDevices.getUserMedia()` and plays incoming voice through the operating system's selected audio route.

Typical headsets expose a hands-free audio profile. The operating system controls Bluetooth audio routing, profile negotiation and microphone selection. Browser APIs cannot generally force a particular Bluetooth profile, guarantee headset selection or access vendor-specific intercom protocols.

The phone and headset may negotiate a narrower speech bandwidth when using Bluetooth hands-free audio than when playing music. The backend codec cannot restore frequency information already lost at the headset or Bluetooth layer.

Compatibility verification must include Cardo, Sena, Midland, Interphone and generic Bluetooth headsets across different phone models. Support is based on tested bidirectional audio behavior, not brand membership alone.

Web Bluetooth is unnecessary for the core experience and is outside the initial architecture.

### 4.2 Web application

SvelteKit delivers a responsive, mobile-first application. Use browser-only initialization for microphone capture, LiveKit connections and Web Audio. Keep real-time voice state in a client-side session controller independent of route changes.

Suggested client modules:

| Module | Responsibility |
|---|---|
| Session controller | Connect, disconnect, restore state and coordinate reconnects |
| Audio controller | Input permission, track publication, mute state and output playback |
| DSP processor | AudioWorklet lifecycle, WASM initialization and fallback |
| Room store | Participant presence, speaking indicators and moderation state |
| Network monitor | WebRTC statistics, connectivity changes and quality indicators |
| Media controls | Capability detection and best-effort Media Session actions |
| PWA updater | Asset versioning, cache management and deferred update activation |

The service worker may cache the application shell for fast launches, but it does not host the WebRTC call or keep the microphone active. Audio capture and processing remain within the page execution context.

Do not force a reload during an active ride. Download new versioned assets in the background when permitted and activate the updated application after the session ends. Maintain compatible backend API contracts while old clients remain connected. Never cache room credentials, invitation secrets or access-token responses.

### 4.3 Application backend

The Go API owns room policy, access control, guest identity, invitation redemption, moderation and LiveKit token issuance. Use the LiveKit server SDK to create rooms with appropriate limits and update participant permissions.

REST endpoints handle durable actions. LiveKit SDK events supply live participant and track state. Signed LiveKit webhooks reconcile backend state and trigger operational events. Webhook processing must tolerate duplicate and out-of-order deliveries; periodic reconciliation repairs missed events.

### 4.4 Media service

Use a selective forwarding unit (SFU). Each publishing rider sends a single microphone track to LiveKit. The SFU forwards Opus packets to interested subscribers, and receivers decode and play the selected tracks locally.

Benefits include one publisher upload per rider, centralized session control and the ability to limit subscribed or published tracks. The SFU avoids audio transcoding and server-side mixing in the initial design.

Audio travels directly between the phone and SFU where ICE negotiation succeeds. TURN is used when a direct media path cannot be established. Prefer UDP and retain TCP/TLS fallback for restricted networks.

## 5. Audio pipeline

```mermaid
flowchart TD
    A["Helmet microphone"] --> B["OS Bluetooth and headset DSP"]
    B --> C["Browser capture and optional built-in DSP"]
    C --> D{"Advanced DSP healthy?"}
    D -->|Yes| E["AudioWorklet + RNNoise WASM"]
    D -->|No| F["Browser-processed track"]
    E --> G["Voice activity, level control"]
    F --> H["Publish mono audio"]
    G --> H
    H --> I["WebRTC Opus"]
    I --> J["LiveKit SFU"]
    J --> K["Receiver decode and playback"]
    K --> L["Helmet speakers"]
```

### 5.1 Capture and processing profiles

Capture audio after an explicit user interaction on an HTTPS origin. Request audio only. Inspect supported constraints and actual track settings because browsers may ignore optional constraints.

**Standard mode**

- Browser-provided echo cancellation, noise suppression and automatic gain control where available.
- Direct publication of the captured microphone track.
- Lowest complexity and preferred fallback when custom processing is unavailable or unstable.

**Enhanced mode**

- Capture with echo cancellation where supported.
- Evaluate browser noise suppression on and off to avoid destructive double suppression.
- Run a configurable high-pass filter, RNNoise, voice activity detection and conservative level control locally.
- Publish the processed track created through a Web Audio media stream destination.
- Revert to Standard mode if custom processing fails. Keep the existing microphone consent and user mute policy intact.

RNNoise uses 48 kHz mono frames, nominally 480 samples per 10 ms processing block. Adapt or resample the actual AudioContext sample rate as required, use bounded buffering between browser render quanta and model blocks, and keep memory allocations outside the real-time processing loop.

Run WASM processing inside AudioWorklet. Initialize the module before publication, preallocate buffers and measure processing deadlines. Do not send raw audio to an external AI service.

### 5.2 Wind and engine noise

Wind turbulence, engine vibration, road noise and helmet acoustics differ from conventional office noise. Avoid aggressive gating or gain amplification that removes consonants or amplifies background sound during speech pauses.

Use representative recordings from consenting riders, including urban traffic, highway speed and different helmet types. Compare the unprocessed, Standard and Enhanced paths with controlled playback and human intelligibility scoring. A longer-term motorcycle-specific model may be trained if RNNoise alone is insufficient.

Strong wind may saturate the physical microphone. Software cannot reconstruct speech that was never captured. Headset microphone placement and wind protection remain essential.

### 5.3 Voice activity and transmission

Use voice activity detection for speaking indicators, optional noise gating and moderated speaker allocation. Preserve natural speech with a short pre-roll where the custom pipeline supports it, appropriate hold time and smooth gain transitions. Do not repeatedly unpublish and recreate tracks for each pause.

Prefer Opus discontinuous transmission (DTX) where negotiated and supported. Use in-band forward error correction (FEC) when supported by the negotiated codec and network behavior. Treat bitrate, DTX and FEC as configuration and measurement tasks rather than guaranteed browser controls.

### 5.4 Latency budget

| Component | Initial engineering budget |
|---|---:|
| Headset capture and Bluetooth path | 20–80 ms |
| Audio capture, processing and packetization | 20–45 ms |
| Network from sender to SFU to receiver | 30–100 ms |
| SFU processing and forwarding | 1–10 ms |
| Receiver jitter buffering, decoding and Bluetooth playback | 30–100 ms |
| Illustrative total | 101–335 ms |

These ranges are assumptions for capacity and performance design. Measure end-to-end delay acoustically on actual headsets. WebRTC RTT alone does not measure mouth-to-ear delay.

## 6. Session and group communication

### 6.1 Room lifecycle

A ride creates an application room with a stable opaque room ID, an invitation and a configured conversation policy. LiveKit hosts the transient media session. The application room can survive a temporary loss of media connectivity.

```mermaid
sequenceDiagram
    participant H as Ride leader
    participant API as Go API
    participant SFU as LiveKit
    participant R as Joining rider

    H->>API: Create ride room
    API->>SFU: Create media room
    API-->>H: Invite link and scoped token
    H->>SFU: Connect and publish audio
    R->>API: Redeem invitation
    API-->>R: Guest session and scoped token
    R->>SFU: Connect and publish if authorized
    SFU-->>H: Participant joined
    SFU-->>R: Subscribe to authorized audio
```

Riders choose a display name and test microphone input and headset output before joining. The host can lock invitations, remove participants, assign moderators and close the room. When a room is closed, deny token issuance and terminate its media session.

A guest identity remains stable across reconnects using a revocable guest session. Joining from a new device creates a separate identity unless an explicit transfer policy is implemented.

### 6.2 Conversation modes

| Mode | Policy |
|---|---|
| Open intercom | All authorized riders may speak simultaneously; initial room cap of 20 |
| Moderated convoy | Up to four authorized microphone publishers at a time; others listen |
| Leader announcement | Leader receives priority and regular audio is attenuated or temporarily excluded |
| Push-to-talk | A rider explicitly requests a speaking slot, subject to room policy |
| Listen only | Microphone publication prohibited by server-side permissions |

For large rooms, the Go backend allocates speaking leases using an atomic policy. A lease is granted only if a slot is available or the role has priority. LiveKit participant permissions enforce publishing eligibility. The control plane should verify that evicted or expired publishers have actually been revoked before admitting replacements when a strict limit is required.

Initial moderated mode may use manually selected speakers or designated leaders. Automatic voice-triggered floor allocation requires careful latency and clipping tests. Do not require a physical headset button for access to an essential speaking mode.

Leader announcements can use dedicated track identification and recipient-side gain control. If priority must be enforced, restrict competing publishers through server-side permissions. Priority notifications are not a guaranteed emergency communication mechanism.

### 6.3 Capacity and bandwidth

For planning, assume an effective on-wire bitrate of **45 kbit/s per actively transmitted and forwarded audio stream**, including an illustrative transport overhead allowance. Real rates vary with packetization, silence suppression, encryption, TURN, IPv4/IPv6 and network conditions.

For N participants and A active publishers, with every rider receiving every other active publisher:

- SFU ingress = A × 45 kbit/s.
- SFU egress = A × (N − 1) × 45 kbit/s.
- Listener download = A × 45 kbit/s.
- Publishing rider download = (A − 1) × 45 kbit/s.

| Room scenario | Active publishers | SFU ingress | SFU egress | Max. rider download |
|---|---:|---:|---:|---:|
| 5 riders, everyone speaking | 5 | 0.225 Mbit/s | 0.90 Mbit/s | 180 kbit/s |
| 20 riders, everyone speaking | 20 | 0.90 Mbit/s | 17.10 Mbit/s | 855 kbit/s |
| 100 riders, all speaking (stress case) | 100 | 4.50 Mbit/s | 445.50 Mbit/s | 4.455 Mbit/s |
| 100 riders, 4 speakers | 4 | 0.18 Mbit/s | 17.82 Mbit/s | 180 kbit/s |
| 100 riders, 1 leader | 1 | 0.045 Mbit/s | 4.455 Mbit/s | 45 kbit/s |

Add bandwidth for signaling, retransmissions, bursts and relay traffic. TURN can introduce an additional media hop and separate network costs. Room capacity is also constrained by client decoding, mixing, battery usage, SFU packet throughput and concurrent rooms.

At 45 kbit/s per stream, four incoming streams consume approximately 81 MB of mobile data per hour before extra overhead. One continuously transmitted outgoing stream adds about 20.25 MB per hour. Actual traffic should be measured in the client.

Horizontal scaling distributes different rooms across SFU nodes. It does not automatically split the forwarding load of one room across several servers. Configure room limits and select node size using benchmarks for the largest supported room.

## 7. Mobile network resilience

Use the LiveKit SDK reconnect lifecycle, ICE recovery and transport negotiation. Maintain logical session membership separately from the transient peer connection.

```mermaid
stateDiagram-v2
    [*] --> Preflight
    Preflight --> Connecting
    Connecting --> Connected
    Connecting --> Disconnected
    Connected --> Reconnecting: Network interrupted
    Reconnecting --> Connected: Media restored
    Connected --> AudioInterrupted: Capture or route lost
    AudioInterrupted --> Connected: Audio recovered
    Reconnecting --> AudioInterrupted: Transport restored, capture unavailable
    Reconnecting --> Disconnected: Retry exhausted
    AudioInterrupted --> Disconnected: Session ended
    Disconnected --> Connecting: Rejoin
    Connected --> [*]: Leave
```

- Distinguish transport connectivity from microphone capture and incoming audio playback. A connected websocket does not prove that voice flows.
- Observe SDK events, track mute/end events, AudioContext state and WebRTC statistics.
- Allow the SDK to reconnect first. If it reports an unrecoverable disconnect, use a bounded, jittered rejoin loop and obtain fresh authorization.
- Preserve explicit rider mute and listen-only settings across reconnects.
- On Bluetooth loss, warn about possible route changes and avoid automatically broadcasting through an unintended microphone. Where route detection is unreliable, clearly document the limitation and require a device check before resuming when necessary.
- Do not buffer and replay old voice after coverage returns. Conversation is real-time.
- Provide distinct audible cues for connection loss, recovery and microphone interruption where playback and execution remain available.
- Never claim recovery while the operating system has suspended the page. Return to a clear recovery state when the page becomes executable again.

Mobile coverage is a hard dependency. Communication stops when no usable internet path exists.

## 8. iOS, Android and lock-screen controls

### 8.1 Platform constraints

Safari and installed web apps can behave differently under iOS background and lock-screen policies. Historical WebKit reports describe microphone interruptions even when received audio continues. The current behavior of any supported iOS release must be validated on actual devices.

Custom AudioWorklet processing, media playback, permission retention and automatic reconnect can have different background lifecycles. A working microphone in a foreground demo is insufficient evidence of reliable locked-screen operation.

Android Chrome and installed PWAs must also be tested with screen lock, battery saver, application switching and manufacturer-specific process management.

### 8.2 Lock-screen integration

Investigate the browser Media Session API for displaying room metadata and standard media controls exposed by the operating system. Register only supported actions, catch unsupported action-handler errors and use an explicit capability matrix.

| Desired action | Browser strategy | Status |
|---|---|---|
| Mute and unmute | Potentially map standard media play/pause actions with explicit user-facing semantics | Experimental |
| Join or leave | Web application controls | Foreground baseline |
| Switch channel | Potentially map a supported next/previous action | Experimental, deferred |
| Headset button controls | Receive system-dispatched media actions if available | Device dependent |
| Custom lock-screen widget | Requires native integration on iOS | Outside scope |
| Keep screen awake | Screen Wake Lock API where appropriate and supported | Foreground-only mitigation |

Media Session provides standard media actions, not arbitrary lock-screen widgets. A handset or headset can intercept those actions. The system may hide controls for a WebRTC call, and a suspended page may be unable to execute callbacks.

Never rely on Media Session or headset button events as a prerequisite for open-microphone conversation. Do not attempt silent audio loops or undocumented background-policy workarounds.

### 8.3 Mandatory device feasibility gate

Build a minimal real two-way WebRTC prototype first. Compare Safari tab, installed iOS web app, Android browser tab and installed Android PWA. Test the direct microphone path and custom DSP path independently.

| Test | Required observation |
|---|---|
| Manual lock and automatic lock | Two-way voice, capture and playback continue |
| 60-minute locked session | No unexplained interruption or one-way audio |
| Background switching | Behavior when opening maps, music or another application |
| Cellular loss and return | Fresh voice is delivered after automatic recovery |
| Bluetooth disconnect/reconnect | Safe route recovery, no unexpected open microphone |
| Incoming telephone call | Clear interruption and post-call recovery |
| AudioWorklet | Processing remains operational or a verified safe fallback works |
| Media Session | Which visible controls and hardware button events actually work |
| Low Power Mode / battery saver | Audio availability, thermal impact and battery drain |

Use a second phone or remote listener to confirm audio delivery while the first phone is locked. Capture timestamps and quality statistics without storing rider speech.

If Safari tabs pass but installed PWAs fail, support the browser tab as the preferred iOS entry point. If neither passes, a screen-on foreground mode can be tested for limited use, but it does not satisfy the core phone-in-pocket requirement. Reassess feasibility or native-app constraints before release.

## 9. User experience and visual design

The interface is optimized for a stationary pre-ride setup and glanceable status during the ride. Riders should configure rooms before moving. No essential action should require navigating small menus while riding.

Use an understated, dark default theme with high text contrast, large touch targets (at least 48 CSS pixels), clear typography and restrained animation. Provide a light/high-visibility theme and never rely on color alone for connection or microphone state.

### 9.1 Screens

| Screen | Main content and actions |
|---|---|
| Start | Create ride, join via code or link, display name |
| Preflight | Microphone permission, audio output test, noise reduction mode, connection quality |
| Active ride | Room name, participant count, current speakers, connection state, mute, leave |
| Host controls | Invite QR, lock room, remove participant, assign leader, choose conversation mode |
| Diagnostics | Audio route information when exposed, DSP status, network metrics and compatibility warnings |

In the active ride view, microphone states must be visually and semantically distinct: transmitting, muted by rider, blocked by host, interrupted by system and disconnected. Connection states include joining, connected, degraded, reconnecting and offline.

Use audio cues sparingly and provide a per-rider volume preference. Avoid repetitive announcements, sudden gain increases and distracting notifications.

Honor safe-area insets, dynamic font sizing and screen reader labels. Authentication and joining should be possible with a minimal number of interactions.

## 10. Control-plane API and data model

### 10.1 Proposed REST interface

| Method | Path | Purpose |
|---|---|---|
| POST | /v1/rooms | Create a room and owner guest session |
| POST | /v1/invitations/redeem | Exchange invitation for authorized membership |
| GET | /v1/rooms/{id} | Retrieve authorized room metadata and policy |
| POST | /v1/rooms/{id}/connection-token | Issue scoped LiveKit connection details |
| POST | /v1/rooms/{id}/invitations | Create or rotate an invitation |
| PATCH | /v1/rooms/{id}/policy | Update room mode, capacity or invitation lock |
| POST | /v1/rooms/{id}/speaker-leases | Request a moderated speaking slot |
| DELETE | /v1/rooms/{id}/speaker-leases/{leaseId} | Release a speaking slot |
| PATCH | /v1/rooms/{id}/members/{memberId} | Update role or moderation state |
| DELETE | /v1/rooms/{id}/members/{memberId} | Revoke membership and remove participant |
| DELETE | /v1/rooms/{id} | Close room |
| POST | /v1/webhooks/livekit | Accept authenticated infrastructure events |

Version API contracts and return structured error codes. Apply authorization checks to every room-scoped operation. Idempotency keys should protect room creation and other retryable mutations.

### 10.2 Persistent entities

| Entity | Core attributes |
|---|---|
| rooms | id, opaque media room name, owner member ID, title, mode, max participants, status, expires_at |
| members | id, room_id, display_name, role, status, joined_at, revoked_at |
| guest_sessions | id, member_id, session digest, expires_at, revoked_at |
| invitations | id, room_id, token digest, expires_at, revoked_at, usage policy |
| audit_events | id, room_id, actor_member_id, event type, timestamp and minimal metadata |

Use UUIDs or cryptographically random identifiers. Protect database consistency with transactions, foreign keys and uniqueness constraints. Temporarily live speaker leases and distributed rate-limit counters may be kept in Redis, with explicit expiry and authoritative reconciliation.

Application state distinguishes an authorized room member from a currently connected media participant. LiveKit supplies current presence and track state. PostgreSQL retains room policy and authorization.

## 11. Security and privacy

- Enforce HTTPS and WSS with valid certificates. Use WebRTC DTLS-SRTP media transport encryption.
- Generate high-entropy invitation secrets, store only secure digests and support rotation, expiration and revocation. Treat short human-readable codes as low-entropy secrets requiring strict rate limits and expiry.
- Prefer invitation tokens in URL fragments, exchanging them through a POST request and removing them from the address bar. Prevent leakage through analytics, logs and referrers.
- Bind revocable guest sessions to room memberships. Use Secure, HttpOnly, SameSite cookies and CSRF protection for cookie-authenticated mutations.
- Generate LiveKit JWTs only within the trusted Go service. Use short-lived tokens (initially 2–5 minutes) with explicit room membership, participant identity, subscribe and publish permissions. Restrict publish-source grants to microphone where applicable.
- Deny stale or unauthorized membership when issuing tokens. Distinguish token expiry at admission from active participant removal. Revocation must also disconnect the existing participant and account for unexpired admission tokens. Ensure the short token lifetime and room-membership enforcement strategy are verified with the selected self-hosted LiveKit deployment.
- Keep LiveKit API secrets, signing keys and database credentials in server-side secret storage.
- Validate signed webhooks, reject replay where applicable and reconcile events idempotently.
- Apply CSP, Permissions-Policy, strict input validation, output escaping, origin checks, request limits and abuse protection.
- Disable recording and egress by default. Never store raw rider audio or send it to external processing services.
- Collect minimal pseudonymous quality telemetry with defined retention. Avoid recording invitation secrets, IP addresses beyond operational necessity, microphone device labels or speech content.
- Restrict administrative service endpoints and metrics to private networks.

DTLS-SRTP protects media in transit to and from the SFU. The SFU is a trusted service boundary in the baseline design. Evaluate LiveKit end-to-end encryption separately if protection from the media infrastructure is required. Validate browser compatibility, independent key distribution, membership changes and recovery before claiming E2EE support.

## 12. Infrastructure and deployment

### 12.1 Prototype topology

```mermaid
flowchart TD
    U["Riders over mobile internet"] -->|HTTPS / WSS| E["Public TLS edge"]
    E --> W["SvelteKit web assets"]
    E --> A["Go API"]
    E --> S["LiveKit signaling"]
    U <-->|UDP / TCP media| S
    U <-->|TURN / TLS fallback| T["Embedded or separate TURN"]
    T <--> S
    A --> D[(PostgreSQL)]
    A --> R[(Redis, optional initially)]
    S --> R
```

Start in a Central European region close to the initial motorcycle groups. A Linux VM with 4 vCPU, 8 GB RAM and a reliable public network interface is a reasonable proof-of-concept starting point, with separate or colocated application and database services according to budget. This is a starting configuration, not a validated production capacity.

Serve the client and API behind the edge. Bind LiveKit signaling to an internal listener and expose the required WebRTC media endpoints directly. Choose embedded TURN first to reduce operational complexity. Use separate coturn when relay isolation or independent scaling is required.

| Example endpoint | Exposure |
|---|---|
| app.example.com:443/TCP | HTTPS client and API |
| rtc.example.com:443/TCP | WSS signaling via TLS proxy |
| 7880/TCP | Internal LiveKit API/signaling port |
| 50000–60000/UDP or configured UDP mux 7882/UDP | Public WebRTC media, choose one configuration |
| 7881/TCP | Public ICE/TCP fallback |
| 3478/UDP | TURN/UDP and STUN when enabled |
| turn.example.com:443/TCP or 5349/TCP | TURN/TLS, dependent on deployment and load balancer topology |

TURN/TLS on port 443 requires a compatible dedicated listener, IP address or L4 routing arrangement to avoid conflict with the HTTPS edge. A conventional HTTP reverse proxy cannot forward TURN as though it were HTTP. Verify external IP advertisement, certificates, DNS, ICE candidates and firewall rules for the final topology.

### 12.2 Production scaling

- Serve versioned web assets through an appropriate CDN.
- Run stateless Go API replicas behind a load balancer.
- Deploy PostgreSQL with backups, restore testing and high availability when required.
- Introduce Redis for LiveKit cluster coordination and distributed ephemeral application state.
- Scale media nodes horizontally across rooms and select the appropriate regional node at room placement.
- Size SFUs and TURN independently using CPU, packets per second, media ingress/egress and relay utilization.
- Keep rooms region-local initially. Consider multi-region placement once actual rider geography requires it.
- Drain media nodes before rolling deployments and avoid intentionally moving active rooms during a ride.
- Keep an explicit capacity margin and reject new rooms or joins gracefully when limits are reached.

## 13. Observability and testing

Collect operational metrics without storing audio.

| Category | Metrics |
|---|---|
| Media quality | RTT, jitter, packet loss, estimated bitrate, concealed samples where exposed |
| Client health | Capture interruptions, AudioContext suspension, DSP fallback, playback errors |
| Connection | Join success, time to first audio, reconnect attempts, time to restored media |
| Capacity | Participants per room, authorized publishers, subscriptions, SFU and TURN traffic |
| Application | API latency, token issuance errors, authorization failures |
| Platform | Browser and OS family/version, coarse device type, compatibility test outcomes |

Use structured logs with correlation IDs. Keep measurement of mouth-to-ear latency separate from WebRTC network statistics, using acoustic or synchronized instrumented tests.

Test with real cellular networks, simulated latency, packet loss, bandwidth throttling, short and long outages, TURN-only connectivity and IP changes. Load-test 20-rider and 100-rider room modes with the expected number of active publishers. Run tests for concurrent rooms, policy races, token replay, abusive invitation attempts and moderation enforcement.

Assess noise reduction with recorded or controlled audio representing wind, engines, traffic and speech at varied speeds, alongside consenting field testers. Measure perceived intelligibility, speech clipping, CPU load, thermal behavior and battery drain over at least one hour.

## 14. Implementation roadmap

| Phase | Deliverables | Exit criteria |
|---|---|---|
| 0 — Device feasibility | Minimal HTTPS WebRTC voice room, direct headset audio, lock-screen and background tests, Media Session experiment | Demonstrated reliable two-way locked-screen audio on explicitly supported device combinations |
| 1 — Core intercom | Go API, guest joins, QR invitations, SvelteKit client, single SFU, basic browser DSP and reconnect | Five-rider field trial with mixed headset brands |
| 2 — Audio enhancement | RNNoise WASM, AudioWorklet, fallback, audio quality measurement | Enhanced mode improves intelligibility without unacceptable latency, battery or background regressions |
| 3 — Group controls | 20-rider open rooms, leader/moderator roles, moderated leases and participant controls | Capacity, permission and live field tests pass |
| 4 — Production readiness | 100-rider moderated rooms, TURN validation, multi-room load tests, monitoring, security review, production deployment | All published room limits and supported device claims verified |
| 5 — Optional extensions | Saved groups, multiple channels, improved headset controls, motorcycle-specific denoising, optional E2EE | Separate validation for each capability |

The primary implementation dependency is Phase 0. A PWA-only solution is viable only where continuous Bluetooth audio and real-time browser execution remain reliable enough during an actual ride.

## 15. Reference repository layout

```text
/
├── architecture.md
├── apps/
│   └── web/                  # SvelteKit client and PWA assets
├── services/
│   └── api/                  # Go control plane
│       ├── cmd/server/
│       └── internal/
│           ├── auth/
│           ├── rooms/
│           ├── invitations/
│           ├── moderation/
│           └── livekit/
├── packages/
│   └── audio-dsp/            # RNNoise WASM and AudioWorklet
├── migrations/               # PostgreSQL migrations
├── infra/
│   ├── compose/
│   ├── livekit/
│   └── proxy/
├── tests/
│   ├── integration/
│   ├── load/
│   └── device-compatibility/
└── docs/
    ├── device-matrix.md
    └── operations.md
```

## 16. References

- [LiveKit — Deployment](https://docs.livekit.io/transport/self-hosting/deployment/)
- [LiveKit — Ports and firewall](https://docs.livekit.io/transport/self-hosting/ports-firewall/)
- [LiveKit — Access tokens and grants](https://docs.livekit.io/frontends/reference/tokens-grants/)
- [LiveKit — Connecting to LiveKit](https://docs.livekit.io/intro/basics/connect/)
- [LiveKit — Room management](https://docs.livekit.io/intro/basics/rooms-participants-tracks/rooms/)
- [LiveKit — Track management](https://docs.livekit.io/intro/basics/rooms-participants-tracks/tracks/)
- [LiveKit — Webhooks and events](https://docs.livekit.io/intro/basics/rooms-participants-tracks/webhooks-events/)
- [MDN — getUserMedia](https://developer.mozilla.org/en-US/docs/Web/API/MediaDevices/getUserMedia)
- [MDN — AudioWorklet](https://developer.mozilla.org/en-US/docs/Web/API/AudioWorklet)
- [MDN — Media Session action handlers](https://developer.mozilla.org/en-US/docs/Web/API/MediaSession/setActionHandler)
- [Xiph.Org — RNNoise](https://github.com/xiph/rnnoise)
- [WebKit issue 239602 — Background audio behavior](https://bugs.webkit.org/show_bug.cgi?id=239602)
- [WebKit issue 241400 — Microphone interruption when locked](https://bugs.webkit.org/show_bug.cgi?id=241400)

Historical issue reports establish a need for device verification. They do not establish the behavior of the current iOS release.
