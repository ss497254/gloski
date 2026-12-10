import type { DeviceClient } from '@/shared/lib/device-client'
import { GloskiError, unwrap, type ListResponse } from '@/shared/api'
import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * Owns directory request state and ignores out-of-order responses.
 *
 * `loading` is true for any request in flight; `firstLoad` only while the
 * folder being asked for has not been shown yet, so a refresh keeps the rows
 * on screen instead of blanking them behind a skeleton.
 */
export function useFileDirectory(device: DeviceClient, queryPath: string) {
  const [data, setData] = useState<ListResponse | null>(null)
  const [dataFor, setDataFor] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [errorCode, setErrorCode] = useState<string | undefined>(undefined)
  const requestRef = useRef(0)

  const loadDirectory = useCallback(
    async (path: string) => {
      const request = ++requestRef.current
      setLoading(true)
      setError('')
      setErrorCode(undefined)
      try {
        const result = await device.getClient().files.list(path)
        if (request === requestRef.current) {
          setData(unwrap(result))
          setDataFor(path)
        }
      } catch (err) {
        if (request === requestRef.current) {
          setError(err instanceof Error ? err.message : 'Failed to load directory')
          setErrorCode(err instanceof GloskiError ? err.code : undefined)
        }
      } finally {
        if (request === requestRef.current) setLoading(false)
      }
    },
    [device]
  )

  useEffect(() => {
    const requestRefForCleanup = requestRef
    void loadDirectory(queryPath)
    return () => {
      requestRefForCleanup.current++
    }
  }, [loadDirectory, queryPath])

  const firstLoad = loading && dataFor !== queryPath
  return { data, loading, firstLoad, error, errorCode, loadDirectory }
}
