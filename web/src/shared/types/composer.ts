export interface AttachedPromptTag {
  id: number
  name: string
  type: 'role' | 'flow'
  content: string
}

export interface AttachedSessionTag {
  id: string
  title: string
}
