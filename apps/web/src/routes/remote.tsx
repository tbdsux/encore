import type { Manifest } from '@encore/protocol';
import {
  Button,
  cn,
  CoverArt,
  Dialog,
  DialogContent,
  DialogTrigger,
  DiscArt,
  focusRing,
  Sheet,
  SheetClose,
  SheetContent,
  SheetTrigger,
  Slider,
  useToast,
} from '@encore/ui';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { type ComponentProps, useState } from 'react';

import { enterHostPin, songSearchQuery } from '../api';
import { Avatar, songCover } from '../components';
import { HostPinForm } from '../host';
import { NextIcon, PlusIcon, QueueIcon, RemoveIcon, SearchIcon, TuneIcon, UpIcon } from '../icons';
import { VOCAL_PRESETS } from '../mix';
import {
  becomeHost,
  type Guest,
  guestById,
  type Profile,
  type QueueAdd,
  type QueueItem,
  type RoomHandle,
  singers,
  useRoom,
} from '../room';

export const Route = createFileRoute('/remote')({ component: Remote });

/** The profile is kept for the night in this browser (plan §7.1); no account. */
const PROFILE_KEY = 'encore.guest';

const AVATARS: Profile['avatar'][] = [
  { emoji: '🦊', color: '#fa8746' },
  { emoji: '🐙', color: '#68cbfb' },
  { emoji: '🌻', color: '#f6c159' },
  { emoji: '🐸', color: '#5fd38d' },
  { emoji: '🦄', color: '#d38cf5' },
  { emoji: '🐳', color: '#4f9dff' },
  { emoji: '🔥', color: '#ff6b5e' },
  { emoji: '🌙', color: '#c9c2ff' },
];

function loadProfile(): Profile | null {
  try {
    const saved: Partial<Profile> | null = JSON.parse(localStorage.getItem(PROFILE_KEY) ?? 'null');
    return typeof saved?.nickname === 'string' && typeof saved.avatar?.emoji === 'string'
      ? (saved as Profile)
      : null;
  } catch {
    // Storage blocked (private mode) or corrupt: ask again.
    return null;
  }
}

/** Guest QR Remote: one thumb, a dim room, no login (DESIGN.md, "The three surfaces"). */
function Remote() {
  const [profile, setProfile] = useState(loadProfile);
  // Joins once there is a profile, with the token kept from earlier tonight if the room still
  // knows it, and reconnects when the phone wakes (plan §13.3). A server runs one room, so the
  // QR's `?room=` code needs no lookup.
  const room = useRoom('guest', profile);

  if (!profile) {
    return (
      <Join
        onJoin={(joined) => {
          try {
            localStorage.setItem(PROFILE_KEY, JSON.stringify(joined));
          } catch {
            // Storage blocked: the profile lasts until the tab closes.
          }
          setProfile(joined);
        }}
      />
    );
  }
  return <Party room={room} profile={profile} />;
}

function Join({ onJoin }: { onJoin: (profile: Profile) => void }) {
  const [nickname, setNickname] = useState('');
  const [avatar, setAvatar] = useState(AVATARS[0]!);
  const name = nickname.trim();

  return (
    <main className="mx-auto grid min-h-dvh max-w-md content-center gap-8 px-5 py-10">
      <div className="grid gap-2">
        <h1 className="font-display text-4xl leading-tight font-heavy">Join the party</h1>
        <p className="text-fg-secondary">
          Pick a name and an avatar for tonight. No account needed.
        </p>
      </div>
      <form
        className="grid gap-6"
        onSubmit={(event) => {
          event.preventDefault();
          if (name) onJoin({ nickname: name, avatar });
        }}
      >
        <label className="grid gap-2">
          <span className="text-sm text-fg-secondary">Your name</span>
          <input
            value={nickname}
            onChange={(event) => setNickname(event.target.value)}
            maxLength={24}
            enterKeyHint="go"
            required
            className={cn(
              'h-touch rounded-sm border border-line-strong bg-surface-sunken px-4 text-lg',
              focusRing,
            )}
          />
        </label>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm text-fg-secondary">Avatar</legend>
          <div className="grid grid-cols-4 gap-3">
            {AVATARS.map((option) => (
              <label key={option.emoji} className="relative">
                <input
                  type="radio"
                  name="avatar"
                  checked={option === avatar}
                  onChange={() => setAvatar(option)}
                  className="peer sr-only"
                />
                <span
                  className="grid aspect-square cursor-pointer place-items-center rounded-lg border-2 border-transparent text-4xl transition-[border-color,scale] duration-(--encore-duration-fast) peer-checked:border-accent-solid peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-focus active:scale-95"
                  style={{
                    backgroundColor: `color-mix(in oklab, ${option.color} 30%, transparent)`,
                  }}
                >
                  {option.emoji}
                </span>
              </label>
            ))}
          </div>
        </fieldset>
        <Button type="submit" size="lg" disabled={!name}>
          Join
        </Button>
      </form>
    </main>
  );
}

function Party({ room, profile }: { room: RoomHandle; profile: Profile }) {
  const toast = useToast();
  const [query, setQuery] = useState('');
  const search = useQuery({ ...songSearchQuery(query), placeholderData: keepPreviousData });
  const results = search.data?.songs ?? [];
  const { state } = room;
  const me = room.session?.guestId;
  // A guest who entered the host PIN runs the queue from here too (plan §8.3).
  const isHost = guestById(state, me ?? '')?.deviceRole === 'host';
  const queue = state?.queue ?? [];
  const current = state?.current;
  const singing = current && singers(state, current, me);
  const [hosting, setHosting] = useState(false);
  const partners = (state?.guests ?? []).filter((guest) => guest.id !== me);

  const add = (song: Manifest, options?: Omit<QueueAdd, 'songId'>) => {
    if (!room.send('queue.add', { songId: song.id, ...options })) {
      toast.add({ title: 'Reconnecting to the party…', description: 'Try again in a moment.' });
      return;
    }
    toast.add({
      title: current ? 'Added to the queue' : 'Starting your song',
      description: song.title,
    });
  };

  return (
    <>
      <main className="mx-auto max-w-md px-4 pt-5 pb-32">
        <header className="flex items-center gap-3">
          <Avatar guest={profile} className="size-touch text-2xl" />
          <p className="grid">
            <span className="text-sm text-fg-secondary">Singing as</span>
            <span className="font-display text-xl leading-tight font-bold">{profile.nickname}</span>
          </p>
          {isHost ? (
            <span className="ml-auto rounded-full bg-accent-soft px-3 py-1 text-sm font-semibold text-accent-solid">
              Host
            </span>
          ) : (
            state?.settings.hostPinEnabled && (
              <Dialog open={hosting} onOpenChange={setHosting}>
                <DialogTrigger render={<Button size="sm" variant="ghost" className="ml-auto" />}>
                  Host? Enter PIN
                </DialogTrigger>
                <DialogContent
                  title="Host the party"
                  description="With the host PIN, this phone skips songs and manages everyone’s requests."
                >
                  <HostPinForm
                    label="Host PIN"
                    action="Host"
                    submit={async (pin) => {
                      await enterHostPin(pin);
                      await becomeHost('guest', profile);
                      room.rejoin();
                    }}
                    onDone={() => {
                      setHosting(false);
                      toast.add({ title: 'You’re a host now' });
                    }}
                  />
                </DialogContent>
              </Dialog>
            )
          )}
        </header>
        {room.status !== 'live' && (
          <output className="mt-4 block rounded-md bg-surface-raised px-4 py-3 text-fg-secondary">
            {room.status === 'waiting'
              ? 'Waiting for the host to start the party. This page joins by itself.'
              : 'Joining the party…'}
          </output>
        )}

        <div className="sticky top-0 z-10 -mx-4 bg-surface-base/90 px-4 py-4 backdrop-blur-md">
          <div className="relative">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-4 -translate-y-1/2 text-fg-muted" />
            <input
              type="search"
              aria-label="Search songs"
              placeholder="Search songs or artists"
              enterKeyHint="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              className={cn(
                'h-touch w-full rounded-full border border-line-strong bg-surface-raised pr-4 pl-12 text-lg placeholder:text-fg-muted',
                focusRing,
              )}
            />
          </div>
        </div>

        <h2 className="sr-only">Songs</h2>
        {results.length === 0 ? (
          <p className="py-8 text-center text-fg-secondary">
            {search.isPending
              ? 'Loading the songs…'
              : search.error
                ? 'Couldn’t reach the song library. Check you’re on the party’s Wi-Fi.'
                : query
                  ? `Nothing matches “${query}”. Try part of a title or an artist’s name.`
                  : 'The library is empty.'}
          </p>
        ) : (
          <ul className="grid grid-cols-2 gap-3">
            {results.map((song) => (
              <li key={song.id}>
                <SongTile
                  song={song}
                  offline={search.data?.offline.includes(song.id) ?? false}
                  partners={partners}
                  onAdd={add}
                />
              </li>
            ))}
          </ul>
        )}
      </main>

      <section
        aria-label="Now playing"
        data-mini-player
        className="fixed inset-x-0 bottom-0 px-3 pb-[calc(0.75rem+env(safe-area-inset-bottom,0px))]"
      >
        <div className="mx-auto flex max-w-md items-center gap-3 rounded-full border border-line-subtle bg-surface-overlay/85 p-1.5 shadow-[0_-1rem_2rem_var(--encore-color-surface-base)] backdrop-blur-xl">
          {current ? (
            <>
              <DiscArt
                label={current.artist ? `${current.title} by ${current.artist}` : current.title}
                {...songCover(current.songId)}
                playing={state?.playback.status === 'playing'}
                className="w-12 shrink-0"
              />
              <p className="grid min-w-0 flex-1">
                <span className="truncate font-semibold">{current.title}</span>
                <span className="truncate text-sm text-fg-secondary">
                  {singing === 'You' ? 'You’re' : singing} singing
                </span>
              </p>
            </>
          ) : (
            <p className="min-w-0 flex-1 truncate pl-4 text-fg-secondary">Nothing playing yet</p>
          )}
          {isHost && current && (
            <Button
              size="icon"
              variant="ghost"
              className="size-touch shrink-0"
              aria-label="Skip to the next song"
              onClick={() => room.send('playback.command', { action: 'next' })}
            >
              <NextIcon />
            </Button>
          )}
          <Sheet>
            <SheetTrigger render={<Button size="lg" variant="secondary" className="px-4" />}>
              <QueueIcon />
              Queue
              <span className="text-fg-secondary tabular-nums">{queue.length}</span>
            </SheetTrigger>
            <SheetContent title="Up next" description="Songs play in turn, one singer at a time.">
              <QueueList
                items={queue}
                room={room}
                isHost={isHost}
                onRemove={(item) => room.send('queue.remove', { queueItemId: item.id })}
                onMove={(item, newIndex) =>
                  room.send('queue.reorder', { queueItemId: item.id, newIndex })
                }
              />
            </SheetContent>
          </Sheet>
        </div>
      </section>
    </>
  );
}

/**
 * A song to queue: a tap adds it as it is, and its options button says how to sing it first. One
 * whose drive is not connected is dimmed and can't be queued.
 */
function SongTile({
  song,
  offline,
  partners,
  onAdd,
}: {
  song: Manifest;
  offline: boolean;
  /** The guests to sing it with. */
  partners: Guest[];
  onAdd: (song: Manifest, options?: Omit<QueueAdd, 'songId'>) => void;
}) {
  return (
    <div className="relative">
      <button
        type="button"
        disabled={offline}
        onClick={() => onAdd(song)}
        className={cn(
          'relative block aspect-square w-full overflow-hidden rounded-lg text-left transition-[scale] duration-(--encore-duration-fast) active:scale-97 disabled:opacity-50 disabled:active:scale-100',
          focusRing,
        )}
      >
        <CoverArt {...songCover(song.id)} className="absolute inset-0 size-full" />
        <span className="absolute inset-0 bg-linear-to-t from-surface-base/90 via-surface-base/20 to-transparent" />
        {!offline && song.capabilities.hasThreeStems && (
          <span className="absolute top-3 left-3 rounded-xs bg-surface-base/70 px-1.5 py-0.5 text-xs font-semibold backdrop-blur-sm">
            Stems ready
          </span>
        )}
        <span className="absolute inset-x-3 bottom-3 grid">
          <span className="font-display text-lg leading-tight font-bold text-balance">
            {song.title}
          </span>
          <span className="flex items-center gap-2 text-sm text-fg-secondary">
            <span className="min-w-0 flex-1 truncate">{song.artist}</span>
            {!offline && (
              <span
                aria-hidden="true"
                className="grid size-7 shrink-0 place-items-center rounded-full bg-accent-solid text-fg-on-accent"
              >
                <PlusIcon className="size-4" />
              </span>
            )}
          </span>
        </span>
        {offline ? (
          // Last in the button, so its name ends with it; drawn top left.
          <span className="absolute top-3 left-3 rounded-xs bg-surface-base/70 px-1.5 py-0.5 text-xs font-semibold backdrop-blur-sm">
            <span className="sr-only">, </span>Drive not connected
          </span>
        ) : (
          <span className="sr-only">, add to queue</span>
        )}
      </button>
      {!offline && (
        <Sheet>
          <SheetTrigger
            render={
              <Button
                size="icon"
                variant="ghost"
                className="absolute top-0 right-0 size-touch text-fg-primary"
                aria-label={`Options for ${song.title}`}
              />
            }
          >
            <span className="grid size-9 place-items-center rounded-full bg-surface-base/70 backdrop-blur-sm">
              <TuneIcon />
            </span>
          </SheetTrigger>
          <SheetContent title={song.title} description={song.artist}>
            <SongOptions
              song={song}
              partners={partners}
              onAdd={(options) => onAdd(song, options)}
            />
          </SheetContent>
        </Sheet>
      )}
    </div>
  );
}

/** How to sing a song (plan §7.2): its key, vocals and duet partner, then into the queue. */
function SongOptions({
  song,
  partners,
  onAdd,
}: {
  song: Manifest;
  partners: Guest[];
  onAdd: (options: Omit<QueueAdd, 'songId'>) => void;
}) {
  const [keyShift, setKeyShift] = useState(0);
  const [vocals, setVocals] = useState('');
  const [partner, setPartner] = useState('');
  const { hasThreeStems, hasTwoStems } = song.capabilities;
  return (
    <div className="grid gap-5">
      <Slider
        label="Key"
        min={-12}
        max={12}
        value={keyShift}
        onValueChange={(value) => setKeyShift(value as number)}
        format={{ signDisplay: 'exceptZero' }}
      />
      {(hasThreeStems || hasTwoStems) && (
        <Choice label="Vocals" value={vocals} onChange={(event) => setVocals(event.target.value)}>
          <option value="">As the host has them</option>
          {Object.entries(VOCAL_PRESETS).map(([preset, { label }]) => (
            <option key={preset} value={preset}>
              {label}
            </option>
          ))}
        </Choice>
      )}
      {partners.length > 0 && (
        <Choice
          label="Sing with"
          value={partner}
          onChange={(event) => setPartner(event.target.value)}
        >
          <option value="">Just me</option>
          {partners.map(({ id, nickname, avatar }) => (
            <option key={id} value={id}>
              {avatar.emoji} {nickname}
            </option>
          ))}
        </Choice>
      )}
      <SheetClose
        render={<Button size="lg" />}
        onClick={() =>
          onAdd({
            ...(keyShift !== 0 && { keyShift }),
            ...(vocals && { vocalPreset: vocals as QueueItem['vocalPreset'] }),
            ...(partner && { duetPartnerId: partner }),
          })
        }
      >
        Add to queue
      </SheetClose>
    </div>
  );
}

/** A labelled pick of one: the phone's own picker, which suits a thumb. */
function Choice({ label, ...props }: { label: string } & ComponentProps<'select'>) {
  return (
    <label className="grid gap-2">
      <span className="text-sm text-fg-secondary">{label}</span>
      {/* The border is the box's, not the picker's, whose arrow ignores padding. */}
      <span
        className={cn(
          'rounded-sm border border-line-strong bg-surface-sunken px-4',
          'has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-focus',
        )}
      >
        <select className="h-touch w-full bg-surface-sunken text-lg outline-none" {...props} />
      </span>
    </label>
  );
}

function QueueList({
  items,
  room,
  isHost,
  onRemove,
  onMove,
}: {
  items: QueueItem[];
  room: RoomHandle;
  isHost: boolean;
  onRemove: (item: QueueItem) => void;
  onMove: (item: QueueItem, newIndex: number) => void;
}) {
  const me = room.session?.guestId;
  if (items.length === 0) {
    return <p className="text-fg-secondary">Nothing queued yet. Tap a song to sing it next.</p>;
  }
  return (
    <ol className="grid gap-1">
      {items.map((item, index) => {
        const mine = item.guestId === me;
        // The host moves any request up a place; guests only swap the order of their own (plan §13.2).
        const above = isHost
          ? index - 1
          : items.findLastIndex((other, i) => i < index && mine && other.guestId === me);
        const guest = guestById(room.state, item.guestId);
        return (
          <li key={item.id} className="flex min-h-touch items-center gap-3">
            <span className="w-5 text-center text-fg-muted tabular-nums">{index + 1}</span>
            {guest && <Avatar guest={guest} className="size-10 text-xl" />}
            <p className="grid min-w-0 flex-1">
              <span className="truncate font-semibold">{item.title}</span>
              <span className="truncate text-sm text-fg-secondary">
                {singers(room.state, item, me)}
              </span>
            </p>
            {above >= 0 && (
              <Button
                size="icon"
                variant="ghost"
                className="size-touch"
                aria-label={`Move ${item.title} up`}
                onClick={() => onMove(item, above)}
              >
                <UpIcon />
              </Button>
            )}
            {/* Guests may remove only their own requests; a host, anyone's (plan §13.2). */}
            {(mine || isHost) && (
              <Button
                size="icon"
                variant="ghost"
                className="size-touch"
                aria-label={`Remove ${item.title}`}
                onClick={() => onRemove(item)}
              >
                <RemoveIcon />
              </Button>
            )}
          </li>
        );
      })}
    </ol>
  );
}
