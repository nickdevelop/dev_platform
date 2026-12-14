// Engine settings DTOs and client calls.
// Mirrors internal/app/settings/engines.go
import { get, mutate } from './client'

export interface StewardConfig {
  model: string
  maxSteps: number
  enableThinking: boolean
  systemPrompt: string
  promptId?: number
  enablePlatformTools: boolean
  enabledTools: string[]
}

export interface BuiltinCoderConfig {
  model: string
  maxSteps: number
  subagentMaxSteps?: number
  permissionMode: string
  systemPrompt: string
  injectPlatformDoc: boolean
  injectUserDoc: boolean
  injectProjectDoc: boolean
  enableSkills: boolean
  enabledTools: string[]
}

export interface OrchestratorConfig {
  model: string
  maxSteps: number
  timeoutSeconds: number
  systemPrompt: string
  autoInjectRoles: boolean
  enabledTools: string[]
}

export interface CoreEngineConfig {
  fallbackModel: string
  enableDebugLog: boolean
  logRetentionDays: number
  searchEngine: string
}

export interface EnginesSetting {
  steward: StewardConfig
  coder: BuiltinCoderConfig
  orchestrator: OrchestratorConfig
  core: CoreEngineConfig
  updatedAt?: string
}

export function getEnginesSettings(): Promise<EnginesSetting> {
  return get<EnginesSetting>('/settings/engines')
}

export function putEnginesSettings(setting: EnginesSetting): Promise<EnginesSetting> {
  return mutate<EnginesSetting>('PUT', '/settings/engines', setting)
}

export interface CoderPluginHookAction {
  mode: 'prompt' | 'script'
  prompt?: string
  toolNames?: string[]
  scriptLang?: string
  scriptCode?: string
}

export interface CoderPlugin {
  id: string
  name: string
  description?: string
  enabled: boolean
  beforeUserMessage?: CoderPluginHookAction | null
  beforeToolCall?: CoderPluginHookAction | null
  afterToolCall?: CoderPluginHookAction | null
  beforeTurnEnd?: CoderPluginHookAction | null
  beforeCompact?: CoderPluginHookAction | null
  createdAt?: string
  updatedAt?: string
}

export type CoderPluginPayload = Omit<CoderPlugin, 'id' | 'createdAt' | 'updatedAt'>

export async function listCoderPlugins(): Promise<CoderPlugin[]> {
  const res = await get<{ plugins: CoderPlugin[] }>('/settings/engines/coder/plugins')
  return res.plugins || []
}

export function createCoderPlugin(payload: CoderPluginPayload): Promise<CoderPlugin> {
  return mutate<CoderPlugin>('POST', '/settings/engines/coder/plugins', payload)
}

export function updateCoderPlugin(id: string, payload: CoderPluginPayload): Promise<CoderPlugin> {
  return mutate<CoderPlugin>('PUT', `/settings/engines/coder/plugins/${encodeURIComponent(id)}`, payload)
}

export function deleteCoderPlugin(id: string): Promise<void> {
  return mutate<void>('DELETE', `/settings/engines/coder/plugins/${encodeURIComponent(id)}`)
}
