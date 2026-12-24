import fs from 'node:fs';
import path from 'node:path';
import {
  DEFAULT_SETTINGS,
  normalizeSettings,
  validateSettings,
  type AppSettings,
  type SettingsSnapshot,
} from '../shared/settings';
import type { Locale } from '../shared/i18n';

export function loadSettingsFile(filePath: string): AppSettings {
  try {
    const raw = JSON.parse(fs.readFileSync(filePath, 'utf8')) as unknown;
    const settings = normalizeSettings(raw);
    if (raw && typeof raw === 'object' && 'apiKeyEnv' in raw) {
      try {
        saveSettingsFile(filePath, settings);
      } catch {
        // Best-effort scrub; the field is already ignored in memory.
      }
    }
    return settings;
  } catch {
    return { ...DEFAULT_SETTINGS };
  }
}

export function saveSettingsFile(filePath: string, settings: AppSettings): void {
  fs.mkdirSync(path.dirname(filePath), { recursive: true });
  const temp = `${filePath}.tmp`;
  fs.writeFileSync(temp, `${JSON.stringify(settings, null, 2)}\n`, 'utf8');
  fs.renameSync(temp, filePath);
}

export function buildSettingsSnapshot(
  settings: AppSettings,
  liveApiKeyConfigured = false,
): SettingsSnapshot {
  return { settings, liveApiKeyConfigured };
}

export function validateRawSettings(raw: unknown, locale: Locale = 'en'): AppSettings {
  const settings = normalizeSettings(raw);
  const error = validateSettings(settings, locale);
  if (error) {
    throw new Error(error);
  }
  return settings;
}

export function buildSidecarArgs(options: {
  settings: AppSettings;
  env: NodeJS.ProcessEnv;
  dataDir: string;
}): string[] {
  const args = [
    '--policy',
    options.settings.policy,
    '--data-dir',
    options.dataDir,
    '--bridge',
    options.env.ICODE_DIVE_BRIDGE || 'auto',
    '--enable-mock-provider',
    '--local-base-url',
    options.settings.localBaseUrl || 'http://127.0.0.1:11435/v1',
    '--local-model',
    options.settings.localModel || 'gemma-4-12b-it',
    '--local-audio-mode',
    options.settings.localAudioMode || 'stt_gemini',
    '--local-stt-model',
    options.settings.localSttModel || 'gemini-transcribe-1',
    '--dexter-ws-url',
    options.settings.dexterWsUrl || 'ws://127.0.0.1:8765/ws',
    '--dexter-timeout',
    options.env.ICODE_DIVE_DEXTER_TIMEOUT || '20s',
  ];
  if (options.settings.dexterEnabled) {
    args.push('--dexter-for-all');
  }
  return args;
}
