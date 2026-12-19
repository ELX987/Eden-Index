// Appraisal request limits shared by the page and unit tests.
export const MAX_APPRAISAL_BYTES = 256 * 1024

export function textBytes(text) {
  return new TextEncoder().encode(String(text ?? '')).length
}

export function appraisalTooLarge(text) {
  return textBytes(text) > MAX_APPRAISAL_BYTES
}

export function formatBytes(n) {
  return n >= 1024 ? `${(n / 1024).toFixed(1)} KB` : `${n} B`
}
