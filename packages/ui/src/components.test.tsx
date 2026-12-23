import { describe, expect, test } from 'bun:test';

import { fireEvent, render, screen } from '@testing-library/react';

import { CoverArt } from './cover-art';
import { DiscArt } from './disc-art';
import { LyricLine } from './lyric-line';
import { Slider } from './slider';
import { Switch } from './switch';

describe('DiscArt', () => {
  test('is one labelled image whatever the style', () => {
    render(
      <>
        <DiscArt label="Waterloo by ABBA" src="cover.jpg" playing />
        <DiscArt label="Africa by Toto" variant="cd" />
      </>,
    );
    const vinyl = screen.getByRole('img', { name: 'Waterloo by ABBA' });
    expect(vinyl.dataset.variant).toBe('vinyl');
    expect(screen.getByRole('img', { name: 'Africa by Toto' }).dataset.variant).toBe('cd');
    // The cover is decorative inside the labelled disc.
    expect(vinyl.querySelector('img')?.getAttribute('alt')).toBe('');
  });

  test('spins only while playing and never under reduced motion', () => {
    render(<DiscArt label="Paused" />);
    const disc = screen.getByRole('img', { name: 'Paused' }).firstElementChild;
    expect(disc?.className).toContain('[animation-play-state:paused]');
    expect(disc?.className).toContain('motion-reduce:animate-none');
    render(<DiscArt label="Playing" playing />);
    const spinning = screen.getByRole('img', { name: 'Playing' }).firstElementChild;
    expect(spinning?.className).toContain('[animation-play-state:running]');
    expect(spinning?.className).not.toContain('paused');
  });
});

const line = (text: string) => screen.getByText(text).parentElement as HTMLElement;
const progressOf = (text: string) => line(text).style.getPropertyValue('--lyric-progress');

describe('LyricLine', () => {
  test('renders the words once, with a sweep at the given progress', () => {
    render(<LyricLine text="I thought I found the antidote" progress={0.25} />);
    expect(screen.getAllByText('I thought I found the antidote')).toHaveLength(1);
    expect(screen.getByText('I thought I found the antidote').className).toBe('lyric-sweep');
    expect(progressOf('I thought I found the antidote')).toBe('0.25');
    expect(line('I thought I found the antidote').style.getPropertyValue('--lyric-sung')).toBe(
      'var(--encore-lyric-classic-sung)',
    );
  });

  test('clamps progress to 0–1', () => {
    render(
      <>
        <LyricLine text="before" progress={-2} />
        <LyricLine text="after" progress={7} />
        <LyricLine text="unknown" progress={Number.NaN} />
      </>,
    );
    expect(progressOf('before')).toBe('0');
    expect(progressOf('after')).toBe('1');
    expect(progressOf('unknown')).toBe('0');
  });

  test('duet lines use the singer colour and announce the singer', () => {
    render(<LyricLine text="Take a chance on me" singer="B" theme="modern" />);
    expect(line('Take a chance on me').style.getPropertyValue('--lyric-sung')).toBe(
      'var(--encore-color-duet-b)',
    );
    expect(screen.getByText('Singer B:')).toBeTruthy();
  });

  test('a waiting line stays sharp and leaves the singer colour to the line being sung', () => {
    render(<LyricLine text="Next up" singer="B" theme="modern" active={false} />);
    expect(line('Next up').style.filter).not.toContain('blur');
    const badge = line('Next up').querySelector('[aria-hidden="true"]') as HTMLElement;
    expect(badge.style.backgroundColor).toBe('var(--encore-color-fg-muted)');
  });

  test('marks the line being sung', () => {
    render(
      <>
        <LyricLine text="now" />
        <LyricLine text="next" active={false} />
      </>,
    );
    expect(line('now').getAttribute('aria-current')).toBe('true');
    expect(line('next').hasAttribute('aria-current')).toBe(false);
  });
});

test('CoverArt shows its fallback when the cover does not load', () => {
  const fallback = 'data:image/svg+xml,gradient';
  const { container } = render(<CoverArt src="/cover" fallback={fallback} />);
  const img = container.querySelector('img')!;
  fireEvent.error(img); // and again, were the fallback to fail: no loop
  fireEvent.error(img);
  expect(img.getAttribute('src')).toBe(fallback);
});

test('a Slider with a hidden label keeps its name, and reads its value in words', () => {
  render(
    <Slider
      label="Song position"
      hideLabel
      valueText={(ms) => `${ms / 1000} s`}
      value={5000}
      max={9000}
    />,
  );
  const slider = screen.getByRole('slider', { name: 'Song position' });
  expect(slider.getAttribute('aria-valuetext')).toBe('5 s');
  expect(screen.queryByRole('status')).toBeNull(); // no readout
});

test('Slider and Switch take their accessible name from the label', () => {
  render(
    <>
      <Slider label="Key" min={-6} max={6} defaultValue={0} />
      <Switch label="Guide vocals" />
    </>,
  );
  expect(screen.getByRole('slider', { name: 'Key' })).toBeTruthy();
  expect(screen.getByRole('switch', { name: 'Guide vocals' })).toBeTruthy();
});
