// pikewayBulk.ts runs existing single-record operations with bounded concurrency and per-record results.

export interface PikewayBulkResult<T> {
  id: number // Target record identifier.
  value?: T // Returned value after a successful operation.
  error?: unknown // Rejection retained for localized presentation.
  success: boolean // Distinguishes successful void results from failures.
}

export async function pikewayRunBulk<T>(
  ids: readonly number[],
  operation: (id: number) => Promise<T>,
): Promise<PikewayBulkResult<T>[]> {
  const targets = [...new Set(ids)]
  const results: PikewayBulkResult<T>[] = new Array(targets.length)
  let cursor = 0
  await Promise.all(
    Array.from({ length: Math.min(4, targets.length) }, async () => {
      while (cursor < targets.length) {
        const index = cursor++
        const id = targets[index]!
        try {
          results[index] = { id, success: true, value: await operation(id) }
        } catch (error) {
          results[index] = { id, success: false, error }
        }
      }
    }),
  )
  return results
}
