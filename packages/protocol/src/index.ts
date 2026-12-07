/** Wire contract version served by `GET /api/v1/system/info`; bump on breaking changes. */
export const PROTOCOL_VERSION = 1;

export type * from './api.gen';
export type * from './lyrics.gen';
export type * from './manifest.gen';
export type * from './pitch.gen';
