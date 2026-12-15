// The build adapter and its contract test use this single Node API.
// Keep browser application types independent of Node globals.
declare module 'node:fs' {
  export function readFileSync(path: URL | string, encoding: 'utf8'): string;
}
