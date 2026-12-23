import { cn, CoverArt, DiscArt, LyricLine } from '@encore/ui';
import { useQuery } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { useMemo } from 'react';
import { encode } from 'uqr';

import { lyricsQuery, songQuery } from '../api';
import { Avatar, Countdown, songCover } from '../components';
import { useKeepAwake } from '../platform';
import { countdownDots, lineProgress, shownSinger, timedLines, visibleLines } from '../playback';
import {
  guestById,
  type QueueItem,
  type RoomHandle,
  type RoomSnapshot,
  singers,
  usePlaybackPosition,
  useRoom,
} from '../room';

export const Route = createFileRoute('/stage')({ component: Stage });

/** Stage Display: ten feet away, nothing to press (DESIGN.md, "The three surfaces"). */
function Stage() {
  const room = useRoom('stage');
  useKeepAwake(true); // between songs too: guests scan the code then
  const { state } = room;
  const item = state?.current;

  return (
    <div
      data-theme="stage"
      className="fixed inset-0 isolate overflow-hidden bg-surface-base text-fg-primary"
    >
      {state && item ? (
        // Keyed by request, so a new song starts from a clean slate.
        <Singing key={item.id} room={room} state={state} item={item} />
      ) : (
        <Waiting room={room} />
      )}
    </div>
  );
}

/** Between songs: the join code, large, so guests can queue the next one. */
function Waiting({ room }: { room: RoomHandle }) {
  const next = room.state?.queue[0];
  return (
    <div className="grid size-full place-items-center bg-radial-[at_50%_40%] from-accent-solid/15 to-transparent p-[6vh]">
      <div className="grid justify-items-center gap-8 text-center">
        {room.room ? (
          <>
            <p className="font-display text-4xl font-heavy">
              {next
                ? `${next.title}, ${singers(room.state, next)}, is up next`
                : 'Scan to pick a song'}
            </p>
            <JoinCode room={room} large />
          </>
        ) : (
          <p className="max-w-[24ch] font-display text-4xl font-heavy text-balance">
            {room.status === 'waiting'
              ? 'Waiting for the host to start the party'
              : 'Joining the party…'}
          </p>
        )}
      </div>
    </div>
  );
}

function Singing({
  room,
  state,
  item,
}: {
  room: RoomHandle;
  state: RoomSnapshot;
  item: QueueItem;
}) {
  const { playback } = state;
  const { data: song } = useQuery(songQuery(item.songId));
  const { data: lyrics } = useQuery(lyricsQuery(item));
  const duration = song?.durationMs ?? Infinity;
  const ms = Math.min(usePlaybackPosition(playback, room.playbackAt), duration);
  const lyricMs = ms - playback.lyricOffsetMs;
  const lines = useMemo(
    () => (lyrics ? timedLines(lyrics, Number.isFinite(duration) ? duration : 0) : []),
    [lyrics, duration],
  );
  const plain = lyrics?.timingGranularity === 'plain';
  const next = state.queue[0];
  const nextGuest = next && guestById(state, next.guestId);
  // Classic: bold centred lyrics, nothing else. Modern: the record turns beside lyrics where only
  // the line being sung fills with colour.
  const classic = state.settings.stageTheme === 'classic';
  const cover = songCover(item.songId);
  const label = item.artist ? `${item.title} by ${item.artist}` : item.title;

  return (
    <>
      <CoverArt
        {...cover}
        className="absolute inset-0 -z-10 size-full scale-125 opacity-35 blur-3xl"
      />
      <div className="absolute inset-0 -z-10 bg-radial-[at_30%_50%] from-transparent to-surface-base/90" />

      {!classic && (
        <DiscArt
          label={label}
          {...cover}
          playing={playback.status === 'playing'}
          className="absolute top-1/2 -left-[22vh] w-[78vh] -translate-y-1/2"
        />
      )}

      <p className="absolute top-8 right-10 grid justify-items-end text-right">
        <span className="font-display text-xl font-bold">{item.title}</span>
        {item.artist && <span className="text-md text-fg-secondary">{item.artist}</span>}
        <span className="text-md text-fg-secondary">{singers(state, item)} singing</span>
      </p>

      <div
        className={cn(
          'absolute inset-y-0 flex flex-col justify-center gap-6',
          classic ? 'inset-x-[8vw] items-center' : 'right-0 left-[calc(56vh+4vw)] pr-[6vw]',
        )}
      >
        {playback.status === 'loading' ? (
          <p className="font-display text-3xl font-bold text-fg-secondary">Get ready…</p>
        ) : (
          <>
            {!plain && <Countdown dots={countdownDots(lines, lyricMs)} className="text-2xl" />}
            {visibleLines(lines, lyricMs).map(({ line, active }) => (
              <LyricLine
                key={line.id}
                theme={classic ? 'classic' : 'modern'}
                text={line.text}
                singer={shownSinger(line, lines)}
                active={active}
                progress={active ? (plain ? 1 : lineProgress(line, lyricMs)) : 0}
              />
            ))}
          </>
        )}
      </div>

      <div className="absolute inset-x-10 bottom-8 flex items-end justify-between gap-8">
        {next ? (
          <p className="flex items-center gap-4 rounded-full border border-line-subtle bg-surface-raised/70 py-2 pr-6 pl-2 backdrop-blur-md">
            {nextGuest && <Avatar guest={nextGuest} className="size-12 text-2xl" />}
            <span className="grid">
              <span className="text-sm text-fg-secondary">Up next</span>
              <span className="text-lg font-semibold">
                {next.title}, {singers(state, next)}
              </span>
            </span>
          </p>
        ) : (
          <span />
        )}
        {room.room && <JoinCode room={room} />}
      </div>
    </>
  );
}

/** The QR code that opens the guest Remote, with the room code and address beside it. */
function JoinCode({ room, large = false }: { room: RoomHandle; large?: boolean }) {
  const joinUrl = room.room!.joinUrl;
  const address = joinUrl.replace(/^https?:\/\//, '').replace(/\?.*$/, '');
  return (
    <div
      className={cn(
        'flex items-center rounded-lg border border-line-subtle bg-surface-raised/70 backdrop-blur-md',
        large ? 'gap-8 p-6' : 'gap-4 p-3',
      )}
    >
      <QrCode value={joinUrl} className={large ? 'size-[34vh]' : 'size-[16vh]'} />
      <p className="grid justify-items-start gap-1 text-left">
        <span className="text-sm text-fg-secondary">Join the queue</span>
        <span
          className={cn(
            'font-display leading-tight font-heavy tracking-wide',
            large ? 'text-5xl' : 'text-3xl',
          )}
        >
          {room.room!.code}
        </span>
        <span className="text-sm text-fg-secondary">{address}</span>
      </p>
    </div>
  );
}

/**
 * A QR code: dark modules on the lightest surface, the contrast every phone camera reads (some
 * refuse light-on-dark codes).
 */
function QrCode({ value, className }: { value: string; className?: string }) {
  const { size, path } = useMemo(() => {
    const qr = encode(value, { ecc: 'M', border: 2 });
    let d = '';
    qr.data.forEach((row, y) =>
      row.forEach((dark, x) => {
        if (dark) d += `M${x} ${y}h1v1h-1z`;
      }),
    );
    return { size: qr.size, path: d };
  }, [value]);
  return (
    <svg
      viewBox={`0 0 ${size} ${size}`}
      role="img"
      aria-label={`QR code for ${value}`}
      shapeRendering="crispEdges"
      className={cn('shrink-0 rounded-md bg-fg-primary', className)}
    >
      <path d={path} className="fill-surface-base" />
    </svg>
  );
}
