import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';

const routes = [
  'dashboard',
  'market-data',
  'market-directory',
  'exchanges',
  'data-providers',
  'all-symbols',
  'provider-routing',
  'market-sessions',
  'data-pipeline',
  'scheduled-jobs',
  'audit-log',
  'system-health',
  'candles-history',
  'synthetic',
  'indicators',
  'intelligence',
  'intelligence-lab',
  'indicators-intelligence',
  'runtime',
  'releases',
  'diagnostics',
  'storage',
  'settings',
  'security',
];

const dist = resolve(process.cwd(), 'dist');
const indexPath = resolve(dist, 'index.html');
const indexHTML = await readFile(indexPath, 'utf8');

for (const route of routes) {
  const routeDir = resolve(dist, route);
  await mkdir(routeDir, { recursive: true });
  await writeFile(resolve(routeDir, 'index.html'), indexHTML, 'utf8');
}

console.log(`Materialized ${routes.length} QNext Admin pretty routes.`);
