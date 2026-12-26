import {
  isLanguageSetting,
  translate,
  type LanguageSetting,
  type Locale,
} from './i18n';

export type { LanguageSetting } from './i18n';

export type PolicyMode = 'dry-run' | 'review' | 'auto';

export type ActionFeedbackMode = 'auto' | 'full' | 'subtle' | 'off';

export type LocalAudioMode = 'stt_gemini' | 'native' | 'off';

export interface AppSettings {
  version: 1;
  liveProvider: string;
  liveModel: string;
  geminiKeySlot: number;
  liveRegion: string;
  liveWorkspaceId: string;
  liveInputDeviceId: string;
  liveVideoEnabled: boolean;
  liveSpeakReplies: boolean;
  liveFps: number;
  policy: PolicyMode;
  contentProtection: boolean;
  actionFeedback: ActionFeedbackMode;
  onboardingComplete: boolean;
  language: LanguageSetting;
  localBaseUrl: string;
  localModel: string;
  localVisionEnabled: boolean;
  localAudioMode: LocalAudioMode;
  localSttModel: string;
  localIdleShutdownMin: number;
  localShutdownOnClose: boolean;
  dexterEnabled: boolean;
  dexterWsUrl: string;
}

export type SettingsSaveStage = 'saving' | 'restarting' | 'ready' | 'error';

export interface SettingsSaveProgress {
  stage: SettingsSaveStage;
  message?: string;
}

export interface SettingsSnapshot {
  settings: AppSettings;
  liveApiKeyConfigured: boolean;
  geminiSlotsConfigured?: boolean[];
  dataDir?: string;
}

export interface SaveSecretUpdate {
  /** A non-empty string replaces the stored key; null removes it. */
  liveApiKey?: string | null;
}

export const DEFAULT_SETTINGS: AppSettings = {
  version: 1,
  liveProvider: '',
  liveModel: '',
  geminiKeySlot: 1,
  liveRegion: 'cn-beijing',
  liveWorkspaceId: '',
  liveInputDeviceId: '',
  liveVideoEnabled: true,
  liveSpeakReplies: true,
  liveFps: 1,
  policy: 'review',
  contentProtection: false,
  actionFeedback: 'auto',
  onboardingComplete: false,
  language: 'system',
  localBaseUrl: 'http://127.0.0.1:11435/v1',
  localModel: 'gemma-4-12b-it',
  localVisionEnabled: true,
  localAudioMode: 'stt_gemini',
  localSttModel: 'gemini-transcribe-1',
  localIdleShutdownMin: 20,
  localShutdownOnClose: true,
  dexterEnabled: true,
  dexterWsUrl: 'ws://127.0.0.1:8765/ws',
};

const POLICY_MODES = new Set<PolicyMode>(['dry-run', 'review', 'auto']);
const ACTION_FEEDBACK_MODES = new Set<ActionFeedbackMode>(['auto', 'full', 'subtle', 'off']);
const LOCAL_AUDIO_MODES = new Set<LocalAudioMode>(['stt_gemini', 'native', 'off']);

export const ACTION_FEEDBACK_ARG_PREFIX = '--icode-dive-action-feedback=';

export function parseActionFeedback(value: unknown): ActionFeedbackMode | null {
  if (typeof value !== 'string') {
    return null;
  }
  const normalized = value.trim();
  return ACTION_FEEDBACK_MODES.has(normalized as ActionFeedbackMode)
    ? (normalized as ActionFeedbackMode)
    : null;
}

export function normalizeActionFeedback(
  value: unknown,
  fallback: ActionFeedbackMode = 'auto',
): ActionFeedbackMode {
  return parseActionFeedback(value) ?? fallback;
}

export function actionFeedbackArgValue(mode: ActionFeedbackMode): string {
  return `${ACTION_FEEDBACK_ARG_PREFIX}${mode}`;
}

export function actionFeedbackFromArgv(argv: readonly string[]): ActionFeedbackMode | null {
  for (const arg of argv) {
    if (arg.startsWith(ACTION_FEEDBACK_ARG_PREFIX)) {
      return parseActionFeedback(arg.slice(ACTION_FEEDBACK_ARG_PREFIX.length));
    }
  }
  return null;
}

function asString(value: unknown, fallback: string): string {
  return typeof value === 'string' ? value : fallback;
}

function asBoolean(value: unknown, fallback: boolean): boolean {
  return typeof value === 'boolean' ? value : fallback;
}

function asPositiveInt(value: unknown, fallback: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return fallback;
  }
  const truncated = Math.trunc(value);
  return truncated > 0 ? truncated : fallback;
}

export function normalizeSettings(raw: unknown): AppSettings {
  const input = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const policy = POLICY_MODES.has(input.policy as PolicyMode)
    ? (input.policy as PolicyMode)
    : DEFAULT_SETTINGS.policy;
  const language = isLanguageSetting(input.language)
    ? input.language
    : DEFAULT_SETTINGS.language;

  return {
    version: 1,
    liveProvider: asString(input.liveProvider, DEFAULT_SETTINGS.liveProvider).trim().toLowerCase(),
    geminiKeySlot: Math.min(5, asPositiveInt(input.geminiKeySlot, 1)),
    liveModel: asString(input.liveModel, DEFAULT_SETTINGS.liveModel).trim(),
    liveRegion:
      asString(input.liveRegion, DEFAULT_SETTINGS.liveRegion).trim() || DEFAULT_SETTINGS.liveRegion,
    liveWorkspaceId: asString(input.liveWorkspaceId, DEFAULT_SETTINGS.liveWorkspaceId).trim(),
    liveInputDeviceId: asString(input.liveInputDeviceId, DEFAULT_SETTINGS.liveInputDeviceId).trim(),
    liveVideoEnabled: asBoolean(input.liveVideoEnabled, DEFAULT_SETTINGS.liveVideoEnabled),
    liveSpeakReplies: asBoolean(input.liveSpeakReplies, DEFAULT_SETTINGS.liveSpeakReplies),
    liveFps: asPositiveInt(input.liveFps, DEFAULT_SETTINGS.liveFps),
    policy,
    contentProtection: asBoolean(input.contentProtection, DEFAULT_SETTINGS.contentProtection),
    actionFeedback: normalizeActionFeedback(input.actionFeedback, DEFAULT_SETTINGS.actionFeedback),
    onboardingComplete: asBoolean(input.onboardingComplete, DEFAULT_SETTINGS.onboardingComplete),
    language,
    localBaseUrl:
      asString(input.localBaseUrl, DEFAULT_SETTINGS.localBaseUrl).trim() ||
      DEFAULT_SETTINGS.localBaseUrl,
    localModel:
      asString(input.localModel, DEFAULT_SETTINGS.localModel).trim() ||
      DEFAULT_SETTINGS.localModel,
    localVisionEnabled: asBoolean(input.localVisionEnabled, DEFAULT_SETTINGS.localVisionEnabled),
    localAudioMode: LOCAL_AUDIO_MODES.has(input.localAudioMode as LocalAudioMode)
      ? (input.localAudioMode as LocalAudioMode)
      : DEFAULT_SETTINGS.localAudioMode,
    localSttModel:
      asString(input.localSttModel, DEFAULT_SETTINGS.localSttModel).trim() ||
      DEFAULT_SETTINGS.localSttModel,
    localIdleShutdownMin:
      typeof input.localIdleShutdownMin === 'number' && Number.isFinite(input.localIdleShutdownMin)
        ? Math.max(0, Math.min(240, Math.trunc(input.localIdleShutdownMin)))
        : DEFAULT_SETTINGS.localIdleShutdownMin,
    localShutdownOnClose: asBoolean(
      input.localShutdownOnClose,
      DEFAULT_SETTINGS.localShutdownOnClose,
    ),
    dexterEnabled: asBoolean(input.dexterEnabled, DEFAULT_SETTINGS.dexterEnabled),
    dexterWsUrl:
      asString(input.dexterWsUrl, DEFAULT_SETTINGS.dexterWsUrl).trim() ||
      DEFAULT_SETTINGS.dexterWsUrl,
  };
}

export function validateSettings(settings: AppSettings, locale: Locale = 'en'): string | null {
  if (!POLICY_MODES.has(settings.policy)) {
    return translate(locale, 'settings.error.unsupportedPolicy', { policy: settings.policy });
  }
  if (settings.liveProvider.length > 64 || settings.liveWorkspaceId.length > 128) {
    return translate(locale, 'settings.error.providerSettingsTooLong');
  }
  if (settings.liveInputDeviceId.length > 256) {
    return translate(locale, 'settings.error.inputDeviceIdTooLong');
  }
  if (!Number.isFinite(settings.liveFps) || settings.liveFps <= 0 || settings.liveFps > 60) {
    return translate(locale, 'settings.error.liveFpsRange');
  }
  if (settings.liveProvider === 'qwen' && !settings.liveWorkspaceId.trim()) {
    return translate(locale, 'settings.error.qwenWorkspaceRequired');
  }
  return null;
}
