---
title: API
description: The /api/v1 REST API and the party room WebSocket, and where their specs live.
sidebar:
  order: 2
---

Every Encore client talks to the Go core over HTTP and a WebSocket. The server and the desktop app serve both on the same origin as the web app.

| Contract                     | Spec                                                                                                         |
| :--------------------------- | :----------------------------------------------------------------------------------------------------------- |
| `/api/v1` REST endpoints     | [`openapi.yaml`](https://github.com/tbdsux/encore/blob/main/packages/protocol/openapi.yaml) (OpenAPI 3.1)    |
| `/ws/room/:roomId` WebSocket | [`asyncapi.yaml`](https://github.com/tbdsux/encore/blob/main/packages/protocol/asyncapi.yaml) (AsyncAPI 3.1) |

Both reuse the [`.ksong` schemas](/reference/ksong/), so API responses and bundle files share one shape. The specs also describe endpoints and messages that are planned: each says **Not built yet**.

## Versioning

`GET /api/v1/system/info` reports the server's version and `PROTOCOL_VERSION`, the major version of both specs. It changes only on a breaking change.

## Access

- **Host PIN:** with the [host PIN](/guides/party-room/#host-pin) on, requests that change the library, the server or the party need a host token.
- **On the internet:** there is no admin password yet. Don't open a server beyond your network without something in front of it that asks for a login, such as Tailscale or Cloudflare Access.
- **Same site:** a browser may change things, or open the room's socket, only from Encore's own pages. Apps and tools that send no `Origin` header are let through.

## Endpoints in the guides

| Area          | Endpoints                                                                                                                                                             |
| :------------ | :-------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Party room    | `POST /api/v1/rooms` ([the party room](/guides/party-room/))                                                                                                          |
| Music folders | `GET` and `POST /api/v1/library/folders`, `DELETE /api/v1/library/folders/{id}`, `GET /api/v1/library/browse?path=` ([music folders](/guides/library/#music-folders)) |
