// Slash command passthrough helper: platform-owned slash actions have been
// retired so all /command inputs pass directly through to the agent backend.

export interface SlashActionContext {
  projectId: number
  sessionId: string
  findCommand: (name: string) => { name: string; category?: string } | undefined
}

export interface SlashActionResult {
  handled: boolean
  notice?: string
  clearInput?: boolean
}

export async function dispatchSlashCommand(
  _input: string,
  _ctx: SlashActionContext,
): Promise<SlashActionResult> {
  return { handled: false }
}
