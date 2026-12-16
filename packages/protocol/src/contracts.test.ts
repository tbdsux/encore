import { describe, expect, test } from 'bun:test';

import { DiagnosticSeverity, Parser, fromFile } from '@asyncapi/parser';
import { dereference, parse, validate } from '@readme/openapi-parser';
import addFormats from 'ajv-formats';
import Ajv2020 from 'ajv/dist/2020';

import lyricsFixture from '../fixtures/lyrics.json';
import manifestFixture from '../fixtures/manifest.json';
import pitchFixture from '../fixtures/pitch.json';
import lyricsSchema from '../schemas/lyrics.schema.json';
import manifestSchema from '../schemas/manifest.schema.json';
import pitchSchema from '../schemas/pitch.schema.json';
import aiUpgradeDone from '../testdata/ai-upgrade-done.json';
import roomSnapshot from '../testdata/room-snapshot.json';
import { PROTOCOL_VERSION } from './index';

const root = `${import.meta.dir}/..`;
// strictTypes off: the lyrics if/then branches refine properties the root schema already types.
const ajv = new Ajv2020({ allErrors: true, strictTypes: false });
addFormats(ajv);
const validateManifest = ajv.compile(manifestSchema);
const validateLyrics = ajv.compile(lyricsSchema);
const validatePitch = ajv.compile(pitchSchema);

describe('.ksong schemas', () => {
  test.each([
    ['manifest', validateManifest, manifestFixture],
    ['lyrics', validateLyrics, lyricsFixture],
    ['pitch', validatePitch, pitchFixture],
  ] as const)('%s fixture is valid', (_name, check, fixture) => {
    check(fixture);
    expect(check.errors ?? []).toEqual([]);
  });

  test.each([
    '../x.jpg',
    'art/../../x.jpg',
    '/etc/passwd',
    'art\\x.jpg',
    './x.jpg',
    'art//x.jpg',
    '',
  ])('manifest rejects unsafe asset path %p', (path) => {
    const bad = structuredClone(manifestFixture);
    bad.assets.cover.path = path;
    expect(validateManifest(bad)).toBe(false);
  });

  test.each(['art/cover.jpg', '.hidden', '..cover.jpg', 'a b/c-d_e.jpg'])(
    'manifest accepts asset path %p',
    (path) => {
      const ok = structuredClone(manifestFixture);
      ok.assets.cover.path = path;
      expect(validateManifest(ok)).toBe(true);
    },
  );

  test('word-timed lyrics require tokens on every line', () => {
    const bad = structuredClone(lyricsFixture) as { lines: { tokens?: unknown }[] };
    delete bad.lines[0]?.tokens;
    expect(validateLyrics(bad)).toBe(false);
  });

  test('plain lyrics need no timing', () => {
    const plain = {
      formatVersion: 1,
      timingGranularity: 'plain',
      lines: [{ id: 'l1', singer: 'A', lane: 0, text: 'Hello' }],
    };
    expect(validateLyrics(plain)).toBe(true);
  });
});

describe('API specs', () => {
  test('OpenAPI document is valid', async () => {
    const result = await validate(`${root}/openapi.yaml`);
    expect(result).toMatchObject({ valid: true, warnings: [] });
    const doc = await parse(`${root}/openapi.yaml`);
    expect(doc.info.version.split('.')[0]).toBe(String(PROTOCOL_VERSION));
  });

  test('AsyncAPI document is valid', async () => {
    const { document, diagnostics } = await fromFile(new Parser(), `${root}/asyncapi.yaml`).parse();
    const problems = diagnostics.filter((d) => d.severity <= DiagnosticSeverity.Warning);
    expect(problems.map((d) => `${d.path.join('.')}: ${d.message}`)).toEqual([]);
    expect(document?.info().version().split('.')[0]).toBe(String(PROTOCOL_VERSION));
  });

  test('room-snapshot testdata, written by core/party, is a RoomSnapshot', async () => {
    const { document } = await fromFile(new Parser(), `${root}/asyncapi.yaml`).parse();
    const schema = document?.components().schemas().get('RoomSnapshot')?.json();
    // The parser marks each schema with x-parser-* keys, which strict mode would refuse.
    const check = new Ajv2020({ allErrors: true, strict: false });
    addFormats(check);
    const isSnapshot = check.compile(schema ?? false); // no RoomSnapshot schema rejects the file
    isSnapshot(roomSnapshot);
    expect(isSnapshot.errors ?? []).toEqual([]);
    expect(roomSnapshot.current?.id).toBe('q3');
  });

  test('ai-upgrade-done testdata is a done Job', async () => {
    const doc = await dereference(`${root}/openapi.yaml`);
    const job = 'components' in doc ? doc.components?.schemas?.Job : undefined;
    const check = ajv.compile(job ?? false); // no Job schema rejects the file
    check(aiUpgradeDone);
    expect(check.errors ?? []).toEqual([]);
    expect(aiUpgradeDone.status).toBe('done');
  });
});
