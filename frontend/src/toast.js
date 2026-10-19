// toast shows a short message in the corner; <Toaster/> (in Layout) renders it.
export function toast(msg, kind = 'info') {
  window.dispatchEvent(new CustomEvent('eden-toast', { detail: { msg, kind, id: Math.random() } }))
}
