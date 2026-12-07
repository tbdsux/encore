import { expect, test } from 'bun:test';

import { render, screen } from '@testing-library/react';

import { Slider } from './slider';
import { Switch } from './switch';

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
