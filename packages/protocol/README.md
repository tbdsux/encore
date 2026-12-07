# @encore/protocol

Authoritative contracts shared by every Encore client and the Go core (plan §11.1, §12, §13).

| Path                    | What it is                                                                    |
| :---------------------- | :---------------------------------------------------------------------------- |
| `schemas/*.schema.json` | JSON Schema 2020-12 for the `.ksong` `manifest`, `lyrics` and `pitch` files   |
| `openapi.yaml`          | OpenAPI 3.1 for the `/api/v1` REST endpoints; references the `.ksong` schemas |
| `asyncapi.yaml`         | AsyncAPI 3.1 for the `/ws/room/:roomId` WebSocket; reuses shapes from OpenAPI |
| `fixtures/`             | One valid example each (a short word-timed duet), checked by the tests        |
| `src/index.ts`          | `PROTOCOL_VERSION`, reported by `GET /api/v1/system/info`                     |

A `.ksong` bundle holds `manifest.json` at its root; every other file is listed in the manifest's `assets` with its bundle-relative path and SHA-256.

## Versioning

`PROTOCOL_VERSION` is the major version of both API specs (`info.version`); a test keeps them in step. Bump all three on a breaking change. The `.ksong` files carry their own `schemaVersion` / `formatVersion`.

## Commands

```bash
bun run test       # validate fixtures against the schemas, and both API specs
bun run typecheck
```

## Package conventions

Every `@encore/*` workspace package follows the same shape:

- `"type": "module"`, `private`, and `exports` pointing straight at `src/*.ts`: no build step, Vite and Bun consume the source ("just-in-time" internal package).
- `tsconfig.json` extends `../../tsconfig.base.json` and adds `"types": ["bun"]`; relative imports omit the `.ts` extension.
- `typecheck` runs `tsc --noEmit` (TypeScript 7 from the root) and `test` runs `bun test`; `bun run check` at the root runs both through Turborepo.
