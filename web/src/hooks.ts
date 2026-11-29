import { useCallback, useEffect, useRef, useState } from 'react'

export interface AsyncState<T> {
  data: T | null
  error: string | null
  loading: boolean
  reload: () => void
}

/** Fetches with abort-on-change; keeps previous data while reloading to avoid flicker. */
export function useAsync<T>(fn: (signal: AbortSignal) => Promise<T>, deps: unknown[]): AsyncState<T> {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [tick, setTick] = useState(0)
  const fnRef = useRef(fn)
  fnRef.current = fn

  useEffect(() => {
    const ctl = new AbortController()
    setLoading(true)
    setError(null)
    fnRef
      .current(ctl.signal)
      .then((d) => {
        if (!ctl.signal.aborted) setData(d)
      })
      .catch((e: unknown) => {
        if (ctl.signal.aborted) return
        setError(e instanceof Error ? e.message : String(e))
      })
      .finally(() => {
        if (!ctl.signal.aborted) setLoading(false)
      })
    return () => ctl.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick])

  const reload = useCallback(() => setTick((t) => t + 1), [])
  return { data, error, loading, reload }
}

export function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

export function usePersistentState<T extends string>(
  key: string,
  initial: T,
  allowed?: readonly T[],
): [T, (v: T | ((prev: T) => T)) => void] {
  const [v, setV] = useState<T>(() => {
    try {
      const saved = localStorage.getItem(key)
      if (saved === null) return initial
      if (allowed && !allowed.includes(saved as T)) return initial
      return saved as T
    } catch {
      return initial
    }
  })
  const set = useCallback(
    (nv: T | ((prev: T) => T)) => {
      setV((prev) => {
        const next = typeof nv === 'function' ? (nv as (p: T) => T)(prev) : nv
        try {
          localStorage.setItem(key, next)
        } catch {
          /* ignore */
        }
        return next
      })
    },
    [key],
  )
  return [v, set]
}

export function usePersistentBool(
  key: string,
  initial: boolean,
): [boolean, (v: boolean | ((prev: boolean) => boolean)) => void] {
  const [v, setV] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem(key)
      if (saved === 'true') return true
      if (saved === 'false') return false
      return initial
    } catch {
      return initial
    }
  })
  const set = useCallback(
    (nv: boolean | ((prev: boolean) => boolean)) => {
      setV((prev) => {
        const next = typeof nv === 'function' ? (nv as (p: boolean) => boolean)(prev) : nv
        try {
          localStorage.setItem(key, String(next))
        } catch {
          /* ignore */
        }
        return next
      })
    },
    [key],
  )
  return [v, set]
}
