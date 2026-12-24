import { ipcMain } from 'electron';
import { IPC } from '../../shared/ipc';
import type { LocalRuntimeStartOptions } from '../../shared/localRuntime';
import type { LocalRuntimeManager } from '../localRuntimeManager';
import type { WindowManager } from '../windowManager';

export interface LocalRuntimeIpcOptions {
  localRuntime: LocalRuntimeManager;
  windows: WindowManager;
}

export function registerLocalRuntimeIpc(options: LocalRuntimeIpcOptions): void {
  const allowed = (sender: Electron.WebContents): boolean => {
    const kind = options.windows.windowKindOf(sender);
    return kind === 'console' || kind === 'onboarding' || kind === 'bar';
  };

  ipcMain.handle(IPC.LOCAL_RUNTIME_STATE, (event) =>
    allowed(event.sender) ? options.localRuntime.refreshStatus() : null,
  );
  ipcMain.handle(
    IPC.LOCAL_RUNTIME_START,
    (event, startOpts?: LocalRuntimeStartOptions) =>
      allowed(event.sender) ? options.localRuntime.start(startOpts) : null,
  );
  ipcMain.handle(
    IPC.LOCAL_RUNTIME_STOP,
    (event, stopOpts?: { stopColab?: boolean; stopDexter?: boolean }) =>
      allowed(event.sender) ? options.localRuntime.stop(stopOpts) : null,
  );
  ipcMain.handle(IPC.LOCAL_RUNTIME_START_DEXTER, (event) =>
    allowed(event.sender) ? options.localRuntime.startDexter() : null,
  );
  ipcMain.handle(IPC.LOCAL_RUNTIME_STOP_DEXTER, (event) =>
    allowed(event.sender) ? options.localRuntime.stopDexter() : null,
  );
  ipcMain.handle(IPC.LOCAL_RUNTIME_CLEAR_LOGS, (event) =>
    allowed(event.sender) ? options.localRuntime.clearLogs() : null,
  );
}
