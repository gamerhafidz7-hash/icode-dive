export type LocalServiceStatus = 'stopped' | 'starting' | 'ready' | 'stopping' | 'error';

export type LocalLogSource = 'colab' | 'dexter' | 'system';

export interface LocalRuntimeLogEntry {
  ts: string;
  source: LocalLogSource;
  level: 'info' | 'warn' | 'error';
  text: string;
}

export interface LocalServiceState {
  status: LocalServiceStatus;
  message: string;
  detail?: string;
}

export interface LocalRuntimeState {
  colab: LocalServiceState;
  dexter: LocalServiceState;
  activeModel: string;
  baseUrl: string;
  visionEnabled: boolean;
  idleShutdownMin: number;
  idleRemainingSec: number | null;
  managedColab: boolean;
  managedDexter: boolean;
  logs: LocalRuntimeLogEntry[];
}

export interface LocalRuntimeStartOptions {
  model?: string;
  baseUrl?: string;
  visionEnabled?: boolean;
  idleShutdownMin?: number;
  startColab?: boolean;
  startDexter?: boolean;
}

export interface LocalRuntimeApi {
  state(): Promise<LocalRuntimeState | null>;
  start(options?: LocalRuntimeStartOptions): Promise<LocalRuntimeState | null>;
  stop(options?: { stopColab?: boolean; stopDexter?: boolean }): Promise<LocalRuntimeState | null>;
  startDexter(): Promise<LocalRuntimeState | null>;
  stopDexter(): Promise<LocalRuntimeState | null>;
  clearLogs(): Promise<LocalRuntimeState | null>;
  onState(listener: (state: LocalRuntimeState) => void): () => void;
  onLog(listener: (entry: LocalRuntimeLogEntry) => void): () => void;
}
