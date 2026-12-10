import { toast } from 'sonner'

/**
 * Copy text to the clipboard and tell the user either way. Clipboard access
 * can be refused by the browser, so the failure is reported, not thrown.
 */
export async function copyText(text: string, successMessage: string, failureMessage: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(successMessage)
  } catch {
    toast.error(failureMessage)
  }
}
