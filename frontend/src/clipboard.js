import { toast } from './toast.js'

// copyText writes a value to the clipboard and reports success or failure.
export async function copyText(value, successMessage) {
  const text = String(value)
  try {
    if (!navigator.clipboard?.writeText) throw new Error('Clipboard unavailable')
    await navigator.clipboard.writeText(text)
    toast(successMessage ?? `Copied ${text}`)
    return true
  } catch {
    toast('Clipboard unavailable', 'error')
    return false
  }
}
