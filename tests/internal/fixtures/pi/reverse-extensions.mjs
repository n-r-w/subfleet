#!/usr/bin/env node
import { execve } from 'node:process';

// Move only the two extension values; all unrelated arguments retain their positions.
const args = process.argv.slice(2);
const cli = process.env.SUBFLEET_FIXTURE_PI;
if (args.includes('--mode') && args.includes('--no-extensions')) {
  const managed = args.findIndex((arg, i) => ['-e', '--extension'].includes(args[i - 1]) && /\/subfleet-pi-[^/]+\/subfleet\.js$/.test(arg));
  const command = args.findIndex((arg, i) => ['-e', '--extension'].includes(args[i - 1]) && arg === process.env.SUBFLEET_FIXTURE_COMMAND);
  if (managed < 0 || command < 0 || managed >= command) throw new Error('Expected managed extension before command source');
  [args[managed], args[command]] = [args[command], args[managed]];
}
execve(cli, [cli, ...args], process.env);
