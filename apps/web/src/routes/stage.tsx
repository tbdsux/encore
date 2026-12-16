import { cn, DiscArt, LyricLine } from '@encore/ui';
import { createFileRoute } from '@tanstack/react-router';

import { Avatar, Countdown, useStageTheme } from '../components';
import { coverUrl, guestById, host, lyrics, nowPlaying, queue } from '../mock';
import {
  countdownDots,
  lineProgress,
  shownSinger,
  useSimulatedClock,
  visibleLines,
} from '../playback';

export const Route = createFileRoute('/stage')({ component: Stage });

/** shortcut: a fixed demo code; the room comes from `POST /rooms` once the Go core exists. */
const ROOM_CODE = 'KR4F';

/** Stage Display: ten feet away, nothing to press (DESIGN.md, "The three surfaces"). */
function Stage() {
  const song = nowPlaying;
  const ms = useSimulatedClock(song.durationMs);
  const next = queue[0];
  const nextGuest = next && (guestById(next.guestId) ?? host);
  // Classic: bold centred lyrics, nothing else. Modern: the record turns beside lyrics where only
  // the line being sung fills with colour.
  const [theme] = useStageTheme();
  const classic = theme === 'classic';

  return (
    <div
      data-theme="stage"
      className="fixed inset-0 isolate overflow-hidden bg-surface-base text-fg-primary"
    >
      <img
        src={coverUrl(song)}
        alt=""
        className="absolute inset-0 -z-10 size-full scale-125 object-cover opacity-35 blur-3xl"
      />
      <div className="absolute inset-0 -z-10 bg-radial-[at_30%_50%] from-transparent to-surface-base/90" />

      {!classic && (
        <DiscArt
          label={`${song.title} by ${song.artist}`}
          src={coverUrl(song)}
          playing
          className="absolute top-1/2 -left-[22vh] w-[78vh] -translate-y-1/2"
        />
      )}

      <p className="absolute top-8 right-10 text-right">
        <span className="block font-display text-xl font-bold">{song.title}</span>
        <span className="text-md text-fg-secondary">{song.artist}</span>
      </p>

      <div
        className={cn(
          'absolute inset-y-0 flex flex-col justify-center gap-6',
          classic ? 'inset-x-[8vw] items-center' : 'right-0 left-[calc(56vh+4vw)] pr-[6vw]',
        )}
      >
        <Countdown dots={countdownDots(lyrics.lines, ms)} className="text-2xl" />
        {visibleLines(lyrics.lines, ms).map(({ line, active }) => (
          <LyricLine
            key={line.id}
            theme={classic ? 'classic' : 'modern'}
            text={line.text}
            singer={shownSinger(line, lyrics.lines)}
            active={active}
            progress={active ? lineProgress(line, ms) : 0}
          />
        ))}
      </div>

      <div className="absolute inset-x-10 bottom-8 flex items-end justify-between gap-8">
        {next && nextGuest ? (
          <p className="flex items-center gap-4 rounded-full border border-line-subtle bg-surface-raised/70 py-2 pr-6 pl-2 backdrop-blur-md">
            <Avatar guest={nextGuest} className="size-12 text-2xl" />
            <span className="grid">
              <span className="text-sm text-fg-secondary">Up next</span>
              <span className="text-lg font-semibold">
                {next.title}, {next.singerName}
              </span>
            </span>
          </p>
        ) : (
          <span />
        )}
        {/* shortcut: room code and address only; the QR code arrives with party rooms (Phase 2). */}
        <p className="grid justify-items-end gap-1 rounded-lg border border-line-subtle bg-surface-raised/70 px-5 py-3 text-right backdrop-blur-md">
          <span className="text-sm text-fg-secondary">Join the queue</span>
          <span className="font-display text-3xl leading-tight font-heavy tracking-wide">
            {ROOM_CODE}
          </span>
          <span className="text-sm text-fg-secondary">{location.host}/remote</span>
        </p>
      </div>
    </div>
  );
}
