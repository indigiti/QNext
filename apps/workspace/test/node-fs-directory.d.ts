// Narrow Node filesystem declaration for the build-time Vela bundle resolver.
declare module 'node:fs' {
  export function readdirSync(path: URL): string[];
}
