import tokens from '@encore/tokens/tokens.json';
import {
  Button,
  Dialog,
  DialogClose,
  DialogContent,
  DialogTrigger,
  DiscArt,
  LyricLine,
  Sheet,
  SheetContent,
  SheetTrigger,
  type Singer,
  Slider,
  Switch,
  Tab,
  Tabs,
  TabsList,
  TabsPanel,
  Tooltip,
  useToast,
} from '@encore/ui';
import { createFileRoute, Link } from '@tanstack/react-router';
import { type ReactNode, useState } from 'react';

import { coverUrl } from '../components';
import { NextIcon } from '../icons';
import { library } from '../mock';
import { tempoRange } from '../playback';

export const Route = createFileRoute('/design')({ component: DesignKit });

type TokenGroup = Record<string, unknown>;

/** Dotted names of every token in `group`, e.g. `surface.base` under `color`. */
function tokenNames(group: TokenGroup, path: string[] = []): string[] {
  return Object.entries(group).flatMap(([key, value]) => {
    if (key.startsWith('$') || typeof value !== 'object' || value === null) return [];
    const name = [...path, key];
    return '$value' in value ? [name.join('.')] : tokenNames(value as TokenGroup, name);
  });
}

const cssVar = (group: string, name: string) =>
  `var(--encore-${group}-${name.replaceAll('.', '-')})`;

/** Every @encore/ui component and token, for checking changes by eye (no Storybook). */
function DesignKit() {
  return (
    <main className="mx-auto grid max-w-5xl gap-14 px-6 py-10">
      <header className="grid gap-2">
        <h1 className="font-display text-5xl leading-tight font-heavy">Design kit</h1>
        <p className="max-w-prose text-fg-secondary">
          Every component in @encore/ui and every token in @encore/tokens, on the app’s own
          stylesheet. The reasoning behind them is in packages/ui/DESIGN.md.{' '}
          <Link to="/" className="text-fg-primary underline underline-offset-4">
            Back to the Controller
          </Link>
        </p>
      </header>

      <Section title="Colour">
        <ul className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-6">
          {tokenNames(tokens.color).map((name) => (
            <li key={name} className="grid gap-2">
              <span
                className="h-16 rounded-md border border-line-subtle"
                style={{ background: cssVar('color', name) }}
              />
              <span className="text-sm">{name}</span>
            </li>
          ))}
        </ul>
      </Section>

      <Section title="Type">
        <ul className="grid gap-3">
          {tokenNames(tokens.font.size)
            .toReversed()
            .map((size) => (
              <li key={size} className="flex items-baseline gap-6">
                <span className="w-10 shrink-0 text-sm text-fg-muted">{size}</span>
                <span
                  className={size.includes('xl') ? 'font-display font-bold' : ''}
                  style={{ fontSize: cssVar('font-size', size) }}
                >
                  Light the paper lanterns
                </span>
              </li>
            ))}
        </ul>
      </Section>

      <Section title="Shape and space">
        <div className="grid gap-8 sm:grid-cols-2">
          <ul className="flex flex-wrap content-start items-start gap-4">
            {tokenNames(tokens.radius).map((radius) => (
              <li key={radius} className="grid justify-items-center gap-2">
                <span
                  className="size-16 border border-line-strong bg-surface-raised"
                  style={{ borderRadius: cssVar('radius', radius) }}
                />
                <span className="text-sm">{radius}</span>
              </li>
            ))}
          </ul>
          <ul className="grid gap-1.5">
            {tokenNames(tokens.space).map((space) => (
              <li key={space} className="flex items-center gap-3">
                <span className="w-10 text-sm text-fg-muted">{space}</span>
                <span
                  className="h-2 rounded-full bg-accent-solid"
                  style={{ width: cssVar('space', space) }}
                />
              </li>
            ))}
          </ul>
        </div>
      </Section>

      <Section title="Buttons">
        <div className="grid gap-4">
          {(['primary', 'secondary', 'ghost', 'danger'] as const).map((variant) => (
            <div key={variant} className="flex flex-wrap items-center gap-3">
              {(['sm', 'md', 'lg'] as const).map((size) => (
                <Button key={size} variant={variant} size={size}>
                  {variant} {size}
                </Button>
              ))}
              <Tooltip content="Next song">
                <Button variant={variant} size="icon" aria-label="Next song">
                  <NextIcon />
                </Button>
              </Tooltip>
              <Button variant={variant} disabled>
                Disabled
              </Button>
            </div>
          ))}
        </div>
      </Section>

      <Section title="Controls">
        <div className="grid gap-8 sm:grid-cols-2">
          <div className="grid gap-5">
            <Slider
              label="Key"
              min={-12}
              max={12}
              defaultValue={2}
              format={{ signDisplay: 'exceptZero' }}
            />
            <Slider
              label="Tempo"
              {...tempoRange}
              step={0.05}
              defaultValue={0.95}
              format={{ style: 'percent' }}
            />
            <Slider
              label="Lead vocal"
              disabled
              defaultValue={0.4}
              format={{ style: 'percent' }}
              max={1}
              step={0.01}
            />
          </div>
          <div className="grid content-start gap-4">
            <Switch label="Fair singer rotation" defaultChecked />
            <Switch label="Host PIN" />
            <Switch label="Guest downloads" disabled />
          </div>
        </div>
        <Tabs defaultValue="local">
          <TabsList>
            <Tab value="local">On this server</Tab>
            <Tab value="online">Online</Tab>
            <Tab value="playlists">Playlists</Tab>
          </TabsList>
          <TabsPanel value="local" className="text-fg-secondary">
            Songs in your library folders, ready offline.
          </TabsPanel>
          <TabsPanel value="online" className="text-fg-secondary">
            Karaoke versions found online, streamed when picked.
          </TabsPanel>
          <TabsPanel value="playlists" className="text-fg-secondary">
            Saved sets for the next party.
          </TabsPanel>
        </Tabs>
      </Section>

      <Section title="Overlays">
        <Overlays />
      </Section>

      <Section title="Disc">
        <Discs />
      </Section>

      <Section title="Lyrics">
        <Lyrics />
      </Section>
    </main>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="grid gap-6 border-t border-line-subtle pt-6">
      <h2 className="font-display text-2xl font-bold">{title}</h2>
      {children}
    </section>
  );
}

function Overlays() {
  const toast = useToast();
  return (
    <div className="flex flex-wrap gap-3">
      <Dialog>
        <DialogTrigger render={<Button variant="secondary" />}>Open dialog</DialogTrigger>
        <DialogContent title="Skip this song?" description="Ben’s song starts right away.">
          <div className="flex justify-end gap-2">
            <DialogClose render={<Button variant="ghost" />}>Keep singing</DialogClose>
            <DialogClose render={<Button variant="danger" />}>Skip song</DialogClose>
          </div>
        </DialogContent>
      </Dialog>
      <Sheet>
        <SheetTrigger render={<Button variant="secondary" />}>Open sheet</SheetTrigger>
        <SheetContent title="Your key" description="Shift the song to suit your voice.">
          <Slider
            label="Key"
            min={-12}
            max={12}
            defaultValue={0}
            format={{ signDisplay: 'exceptZero' }}
          />
        </SheetContent>
      </Sheet>
      <Button
        variant="secondary"
        onClick={() =>
          toast.add({ title: 'Added to queue', description: 'Neon Harbor is number 4.' })
        }
      >
        Show toast
      </Button>
    </div>
  );
}

function Discs() {
  const [playing, setPlaying] = useState(true);
  const song = library[1]!;
  return (
    <div className="grid gap-6">
      <Switch label="Playing" checked={playing} onCheckedChange={setPlaying} />
      <div className="grid max-w-xl grid-cols-2 gap-8">
        {(['vinyl', 'cd'] as const).map((variant) => (
          <figure key={variant} className="grid gap-3">
            <DiscArt
              variant={variant}
              playing={playing}
              src={coverUrl(song)}
              label={`${song.title} by ${song.artist}`}
            />
            <figcaption className="text-center text-sm text-fg-secondary">{variant}</figcaption>
          </figure>
        ))}
      </div>
    </div>
  );
}

const SINGERS: (Singer | undefined)[] = [undefined, 'A', 'B', 'both', 'backing'];

function Lyrics() {
  const [progress, setProgress] = useState(0.45);
  return (
    <div className="grid gap-8">
      <Slider
        label="Sung"
        className="max-w-sm"
        value={progress}
        onValueChange={(value) => setProgress(value as number)}
        min={0}
        max={1}
        step={0.01}
        format={{ style: 'percent' }}
      />
      {(['classic', 'modern'] as const).map((theme) => (
        <div key={theme} className="grid gap-3 rounded-lg bg-surface-sunken p-6">
          <h3 className="text-sm text-fg-muted">{theme}</h3>
          {SINGERS.map((singer) => (
            <LyricLine
              key={singer ?? 'solo'}
              theme={theme}
              singer={singer}
              progress={progress}
              text={singer ? `Carry them home (${singer})` : 'Light the paper lanterns'}
            />
          ))}
          <LyricLine theme={theme} active={false} text="The next line waits its turn" />
        </div>
      ))}
    </div>
  );
}
