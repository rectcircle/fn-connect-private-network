import { common } from '@kit.AbilityKit';
import bridge from 'libfncpnbridge.so';
import { SystemAdapter } from './SystemAdapter';

let context: common.Context | undefined;
let adapter: SystemAdapter | undefined;
let starting: Promise<void> | undefined;
let directory: string = '';
export function configureEntryCore(value: common.Context): void { context = value; }
// Application lifecycle adapter only; measurement policy remains in Go.
export async function startEntryCore(path: string): Promise<void> {
  if (!starting) {
    starting = (async (): Promise<void> => {
      if (!context) { throw new Error('Application context is unavailable'); }
      directory = path;
      adapter = new SystemAdapter(context, path);
      adapter.register();
      try {
        const reply = JSON.parse(await bridge.invoke(6, path)) as InitReply;
        if (!reply.ok) { throw new Error('Entry core could not start'); }
      } catch (error) {
        await adapter.close(); adapter = undefined; bridge.clearSystem(); throw error as Error;
      }
    })();
    starting.catch(() => { starting = undefined; });
  }
  await starting;
}
interface InitReply { version: number; ok: boolean; }
export async function stopEntryCore(): Promise<void> {
  if (!starting) { return; }
  await starting;
  const reply = JSON.parse(await bridge.invoke(7, directory)) as InitReply;
  if (!reply.ok) { throw new Error('Entry core cleanup failed'); }
  await adapter?.close(); adapter = undefined; starting = undefined;
  bridge.clearSystem();
}
