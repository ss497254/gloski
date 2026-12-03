/** Plain words for a folder that could not be listed, chosen by error code. */
export interface ListErrorText {
  title: string
  description: string
  /** Offer "Go to parent" (the folder above may still be readable). */
  showParent: boolean
}

export function describeListError(code: string | undefined, message: string): ListErrorText {
  switch (code) {
    case 'file_not_found':
      return { title: 'This folder does not exist', description: message, showParent: true }
    case 'permission_denied':
      return {
        title: 'No permission to open this folder',
        description: "The device's agent runs as a user that cannot read it. " + message,
        showParent: true,
      }
    case 'path_not_allowed':
      return {
        title: 'Outside the allowed folders',
        description: 'This device only allows browsing inside its allowed roots.',
        showParent: false,
      }
    case 'agent_offline':
      return { title: 'The device is offline', description: message, showParent: false }
    case 'agent_timeout':
      return { title: 'The device did not answer in time', description: message, showParent: false }
    default:
      return { title: 'Cannot list this folder', description: message, showParent: true }
  }
}
