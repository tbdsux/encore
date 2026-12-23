/**
 * The party room (plan §7, §13.2): the session that joins it, its WebSocket, and the state the
 * hub sends: queue, song being sung, guests, settings and the playback clock.
 */
import type { components } from '@encore/protocol';
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';

import { api, onHostTokenChange, storedHostToken, storeHostToken } from './api';

export type Room = components['schemas']['Room'];
export type RoomSettings = components['schemas']['RoomSettings'];
export type Avatar = components['schemas']['Avatar'];
export type Session = components['schemas']['JoinResponse'];

/* Mirrors of asyncapi.yaml's schemas: the room's WebSocket payloads are not generated yet. */

export type Guest = {
  id: string;
  nickname: string;
  avatar: Avatar;
  deviceRole: 'guest' | 'host' | 'stage';
};

/** The profile a guest joins with (JoinRequest). */
export type Profile = Pick<Guest, 'nickname' | 'avatar'>;

export type QueueItem = {
  id: string;
  guestId: string;
  singerName: string;
  songId: string;
  title: string;
  artist?: string;
  duetPartnerId?: string;
  keyShift: number;
  vocalPreset: 'full_backing' | 'guide_vocals' | 'acapella';
};

/** A request to queue (`queue.add`): a library song, and how its guest wants to sing it. */
export type QueueAdd = Pick<QueueItem, 'songId'> &
  Partial<Pick<QueueItem, 'keyShift' | 'vocalPreset' | 'duetPartnerId'>>;

export type PlaybackState = {
  status: 'idle' | 'loading' | 'playing' | 'paused';
  songId: string | null;
  mediaPosMs: number;
  serverTimestampMs: number;
  tempo: number;
  keyShift: number;
  stemGains: { instrumental: number; backing: number; lead: number };
  lyricOffsetMs: number;
  theme: RoomSettings['stageTheme'];
  rubyGuide: unknown;
};

export type RoomSnapshot = {
  roomId: string;
  settings: RoomSettings;
  guests: Guest[];
  queue: QueueItem[];
  current: QueueItem | null;
  playback: PlaybackState;
};

/** Who this page is in the room: the host's Controller, a guest's phone, or the Stage, which only watches. */
export type Role = 'host' | 'guest' | 'stage';

/** What the room looks like from this page. */
export type RoomView = {
  /**
   * `waiting`: no room to join yet (the host hasn't opened Encore), or no server answers. `pin`:
   * the Host PIN is on and this browser has no host token: the host enters the PIN, then rejoins.
   */
  status: 'connecting' | 'live' | 'waiting' | 'pin';
  room?: Room;
  /** This page's guest id and token; none for the Stage. */
  session?: Session;
  state?: RoomSnapshot;
  /** `performance.now()` when `state.playback` arrived: its clock runs from then. */
  playbackAt: number;
};

/** The hub's frames: `{ type, payload }`. */
type Frame =
  | { type: 'room.snapshot'; payload: RoomSnapshot }
  | { type: 'queue.updated'; payload: { items: QueueItem[]; current: QueueItem | null } }
  | { type: 'playback.state'; payload: PlaybackState };

/** The song position `state` stands for, `now - at` ms after it arrived (both `performance.now()`). */
export function playbackPosition(state: PlaybackState, at: number, now: number): number {
  return state.status === 'playing'
    ? state.mediaPosMs + (now - at) * state.tempo
    : state.mediaPosMs;
}

/** A guest by id, for their avatar. */
export const guestById = (state: RoomSnapshot | undefined, id: string) =>
  state?.guests.find((guest) => guest.id === id);

/** Who sings a request, with the duet partner its guest picked; guest `me` reads as "You". */
export function singers(state: RoomSnapshot | undefined, item: QueueItem, me?: string): string {
  const singer = me !== undefined && item.guestId === me ? 'You' : item.singerName;
  const partner = item.duetPartnerId && guestById(state, item.duetPartnerId);
  return partner ? `${singer} & ${partner.id === me ? 'you' : partner.nickname}` : singer;
}

const SESSION_KEYS = { host: 'encore:room-host', guest: 'encore:room-guest' } as const;

function storedSession(role: Role): Session | undefined {
  if (role === 'stage') return undefined;
  try {
    const saved: Session | null = JSON.parse(localStorage.getItem(SESSION_KEYS[role]) ?? 'null');
    return typeof saved?.guestToken === 'string' ? saved : undefined;
  } catch {
    return undefined; // storage blocked or corrupt: join again
  }
}

function storeSession(role: Role, session: Session | undefined) {
  if (role === 'stage') return;
  try {
    if (session) localStorage.setItem(SESSION_KEYS[role], JSON.stringify(session));
    else localStorage.removeItem(SESSION_KEYS[role]);
  } catch {
    // storage blocked: the session lasts until the page closes
  }
}

/** The active room, `null` when there is none yet; throws when no server answers. */
async function activeRoom(client = api): Promise<Room | null> {
  const { data, response } = await client.GET('/rooms/active');
  if (response.status === 404) return null;
  if (!data) throw new Error('The Encore server did not answer.');
  return data;
}

/**
 * Hosts the party with this browser's host token, starting the room if there is none, and keeps
 * the session as `role`'s: the Controller's as "Host", or a guest's phone's as `profile`. `null`
 * when the Host PIN is on and the server didn't take the token.
 */
async function host(role: 'host' | 'guest', profile?: Profile, client = api) {
  const token = storedHostToken();
  // A guest of the room stays the same guest, its requests still its own.
  const guestToken = storedSession(role)?.guestToken;
  const { data, error, response } = await client.POST('/rooms', {
    headers: token ? { Authorization: `Bearer ${token.token}` } : {},
    body: profile || guestToken ? { ...profile, guestToken } : undefined,
  });
  if (response.status === 403) return null;
  if (!data) throw new Error(error?.detail ?? 'Could not start the party room.');
  storeSession(role, data);
  if (data.hostToken) storeHostToken(data.hostToken);
  return data;
}

/**
 * Makes this page a host of the party with the host token from `enterHostPin`: a guest's phone
 * (the same guest, or a new one as `profile`), or the Controller. The page then rejoins to use
 * the session.
 */
export async function becomeHost(role: 'host' | 'guest', profile?: Profile, client = api) {
  const session = await host(role, profile, client);
  if (!session) throw new Error('The host PIN is on: enter it to host.');
  return session;
}

/**
 * The room to connect to and who this page is in it: the session kept from the last visit when
 * its room is still the active one, else a new one (the host starts the room if there is none).
 * `null` when there is no room for a guest or the Stage yet; `pin` when the host needs the PIN.
 */
export async function findSession(
  role: Role,
  profile?: Profile,
  client = api,
): Promise<{ room: Room; session?: Session } | 'pin' | null> {
  const room = await activeRoom(client);
  const kept = storedSession(role);
  if (room && kept?.room.id === room.id) return { room, session: kept };
  if (role === 'host') {
    const session = await host(role, undefined, client);
    return session ? { room: session.room, session } : 'pin';
  }
  if (!room) return null;
  if (role === 'stage' || !profile) return { room };
  const { data, error } = await client.POST('/rooms/{roomId}/join', {
    params: { path: { roomId: room.id } },
    body: profile,
  });
  if (!data) throw new Error(error?.detail ?? 'Could not join the party.');
  storeSession(role, data);
  return { room, session: data };
}

/**
 * The room socket's address. Web pages reach it where they came from; the desktop app's pages
 * (`mygo://localhost`, or `http://mygo.localhost` on Windows, whose schemes carry no WebSockets)
 * reach the app's own LAN server, on the port of its join URL.
 */
export function socketUrl(
  room: Room,
  token: string | undefined,
  page = globalThis.location,
): string {
  const web =
    (page.protocol === 'https:' || page.protocol === 'http:') && page.hostname !== 'mygo.localhost';
  const origin = web
    ? `${page.protocol === 'https:' ? 'wss' : 'ws'}://${page.host}`
    : `ws://localhost:${new URL(room.joinUrl).port || '80'}`;
  const query = token ? `?token=${encodeURIComponent(token)}` : '';
  return `${origin}/ws/room/${encodeURIComponent(room.id)}${query}`;
}

/** Retry delays after a failed connection, in ms; the last one repeats. */
const BACKOFF = [1000, 2000, 4000, 10_000];
/** Hidden this long, a phone's socket is likely dead though it looks open (plan §13.3). */
const STALE_AFTER_HIDDEN_MS = 5000;

export type Connection = {
  /** Sends a command; false when the socket isn't open, so the caller can say so. */
  send: (type: string, payload: unknown) => boolean;
  /** Connects again now, with the session kept by then (after `becomeHost`, say). */
  rejoin: () => void;
  close: () => void;
};

/**
 * Joins the room as `role` and keeps the socket open: it reconnects after a drop, at once when the
 * page comes back from the background, and joins again when the room no longer knows its token.
 */
export function connectRoom(
  role: Role,
  profile: () => Profile | undefined,
  onChange: (view: RoomView) => void,
  { WebSocketImpl = globalThis.WebSocket, client = api } = {},
): Connection {
  let view: RoomView = { status: 'connecting', playbackAt: 0 };
  let socket: WebSocket | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let closed = false;
  let hiddenAt = 0;
  const update = (next: Partial<RoomView>) => {
    view = { ...view, ...next };
    if (!closed) onChange(view);
  };

  const reconnect = (delay: number) => {
    clearTimeout(retry);
    retry = setTimeout(() => void open(), delay);
  };
  const failed = () => reconnect(BACKOFF[Math.min(failures++, BACKOFF.length - 1)]!);

  async function open() {
    if (closed) return;
    let found;
    try {
      found = await findSession(role, profile(), client);
    } catch {
      update({ status: 'waiting' });
      return failed();
    }
    if (closed) return;
    if (found === 'pin') {
      update({ status: 'pin', session: undefined, state: undefined });
      return; // until the host enters the PIN and rejoins
    }
    if (!found) {
      update({ status: 'waiting', room: undefined, state: undefined });
      return failed();
    }
    const { room, session } = found;
    update({ room, session });
    const ws = new WebSocketImpl(socketUrl(room, session?.guestToken));
    socket = ws;
    let opened = false;
    let hydrated = false;
    ws.addEventListener('open', () => {
      opened = true;
    });
    ws.addEventListener('message', (event: MessageEvent<string>) => {
      const frame = JSON.parse(event.data) as Frame;
      const at = performance.now();
      if (frame.type === 'room.snapshot') {
        hydrated = true;
        failures = 0;
        update({ status: 'live', state: frame.payload, playbackAt: at });
      } else if (view.state && frame.type === 'queue.updated') {
        const { items, current } = frame.payload;
        update({ state: { ...view.state, queue: items, current } });
      } else if (view.state && frame.type === 'playback.state') {
        update({ state: { ...view.state, playback: frame.payload }, playbackAt: at });
      }
    });
    ws.addEventListener('close', () => {
      if (socket !== ws || closed) return;
      socket = undefined;
      // Open, then closed before the snapshot: the room doesn't know this token. Join again.
      if (opened && !hydrated && session) storeSession(role, undefined);
      update({ status: 'connecting' });
      failed();
    });
  }

  const restart = () => {
    const old = socket;
    socket = undefined;
    old?.close();
    update({ status: 'connecting' });
    reconnect(0);
  };
  const onVisibility = () => {
    if (document.visibilityState === 'hidden') {
      hiddenAt = performance.now();
      return;
    }
    const stale = hiddenAt > 0 && performance.now() - hiddenAt >= STALE_AFTER_HIDDEN_MS;
    if (socket?.readyState !== WebSocketImpl.OPEN || stale) restart();
  };
  document.addEventListener('visibilitychange', onVisibility);
  void open();

  return {
    send(type, payload) {
      if (socket?.readyState !== WebSocketImpl.OPEN || view.status !== 'live') return false;
      socket.send(JSON.stringify({ type, payload }));
      return true;
    },
    rejoin: restart,
    close() {
      closed = true;
      clearTimeout(retry);
      document.removeEventListener('visibilitychange', onVisibility);
      socket?.close();
    },
  };
}

export type RoomHandle = RoomView & Pick<Connection, 'send' | 'rejoin'>;

/**
 * This page in the party room, as `role`; a guest joins once `profile` is set. `send` keeps its
 * identity across renders.
 */
export function useRoom(role: Role, profile?: Profile | null): RoomHandle {
  const [view, setView] = useState<RoomView>({ status: 'connecting', playbackAt: 0 });
  const connection = useRef<Connection>(undefined);
  // Read when (re)joining: a new profile needs no new connection.
  const latestProfile = useRef(profile);
  useEffect(() => {
    latestProfile.current = profile;
  });
  const waitForProfile = role === 'guest' && !profile;
  useEffect(() => {
    if (waitForProfile) return;
    const conn = connectRoom(role, () => latestProfile.current ?? undefined, setView);
    connection.current = conn;
    return () => conn.close();
  }, [role, waitForProfile]);
  const send = useCallback<Connection['send']>(
    (type, payload) => connection.current?.send(type, payload) ?? false,
    [],
  );
  const rejoin = useCallback(() => connection.current?.rejoin(), []);
  return { ...view, send, rejoin };
}

/** This browser's host token, kept current (see `enterHostPin`). */
export function useHostToken(): string | undefined {
  return useSyncExternalStore(
    onHostTokenChange,
    () => storedHostToken()?.token,
    () => undefined,
  );
}

/** The room's song position, updated every frame while it plays. */
export function usePlaybackPosition(state: PlaybackState | undefined, at: number): number {
  const [ms, setMs] = useState(0);
  useEffect(() => {
    if (!state) return;
    let frame = requestAnimationFrame(function tick() {
      setMs(playbackPosition(state, at, performance.now()));
      frame = requestAnimationFrame(tick);
    });
    return () => cancelAnimationFrame(frame);
  }, [state, at]);
  return ms;
}

/** What the Controller reports of its player; the hub stamps the time and theme. */
export type PlaybackReport = Omit<PlaybackState, 'serverTimestampMs' | 'theme' | 'rubyGuide'>;

/** How far the player may stray from the clock the room was last given before it's told again. */
const DRIFT_MS = 150;
/** A playing song's clock is sent at least this often, for screens that missed a change. */
const HEARTBEAT_MS = 5000;

/** Whether `next` tells the room something `last`, sent `elapsed` ms ago, doesn't. */
export function reportChanged(last: PlaybackReport, next: PlaybackReport, elapsed: number) {
  const expected =
    last.status === 'playing' ? last.mediaPosMs + elapsed * last.tempo : last.mediaPosMs;
  const { stemGains: a } = last;
  const { stemGains: b } = next;
  return (
    last.status !== next.status ||
    last.songId !== next.songId ||
    last.tempo !== next.tempo ||
    last.keyShift !== next.keyShift ||
    last.lyricOffsetMs !== next.lyricOffsetMs ||
    a.instrumental !== b.instrumental ||
    a.backing !== b.backing ||
    a.lead !== b.lead ||
    Math.abs(next.mediaPosMs - expected) > DRIFT_MS ||
    (next.status === 'playing' && elapsed >= HEARTBEAT_MS)
  );
}

/**
 * The Controller's half of the shared clock: sends `read()` as `playback.state` whenever it
 * changes, the player strays from it (a seek), and every few seconds while playing.
 */
export function usePublishPlayback(send: Connection['send'], read: () => PlaybackReport) {
  const latest = useRef(read);
  useEffect(() => {
    latest.current = read;
  });
  useEffect(() => {
    let last: { report: PlaybackReport; at: number } | undefined;
    const tick = () => {
      const report = latest.current();
      const now = performance.now();
      if (last && !reportChanged(last.report, report, now - last.at)) return;
      const state: PlaybackState = {
        ...report,
        serverTimestampMs: Date.now(),
        theme: 'lyrics_first', // the hub puts the room's theme in
        rubyGuide: null,
      };
      if (send('playback.state', state)) last = { report, at: now };
    };
    tick();
    const timer = setInterval(tick, 250);
    return () => clearInterval(timer);
  }, [send]);
}

/** Changes the room's settings, with the host's token. */
export async function updateRoomSettings(
  session: Session,
  body: components['schemas']['RoomSettingsUpdate'],
  client = api,
): Promise<RoomSettings> {
  const { data, error } = await client.PATCH('/rooms/{roomId}/settings', {
    params: { path: { roomId: session.room.id } },
    headers: { Authorization: `Bearer ${session.guestToken}` },
    body,
  });
  if (!data) throw new Error(error?.detail ?? 'Could not change the room’s settings.');
  return data;
}
