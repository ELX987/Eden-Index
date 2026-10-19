// Contexts linking a dashboard bubble to the Card/Stat it wraps.
import { createContext, useContext } from 'react'

// BubbleTools carries a bubble's controls (collapse, hide, move) into the
// header of the Card or Stat it wraps.
export const BubbleTools = createContext(null)

// BubbleState gives a bubble's content its saved selections.
export const BubbleState = createContext(null)

// useBubbleState is useState for selections inside a bubble, saved per tab.
// valid(value) rejects stale or hand-edited values so the default is used.
export function useBubbleState(key, initial, valid = () => true) {
  const ctx = useContext(BubbleState)
  const saved = ctx?.state?.[key]
  const value = saved !== undefined && valid(saved) ? saved : initial
  const set = (v) => ctx?.set(key, typeof v === 'function' ? v(value) : v)
  return [value, set]
}
