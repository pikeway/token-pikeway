import { ref } from 'vue'

// useStepUp.ts coordinates sensitive actions with a TOTP verification dialog. An action
// that reports STEP_UP_REQUIRED waits for the dialog result and retries once after
// verification. Blocked prerequisites propagate their original error, and cancellation
// produces a recognizable sentinel error for callers.
//
// Each controller stores one pending dialog resolver, so callers serialize prompts and
// sensitive actions sharing that controller. Opening another prompt replaces the resolver
// for the previous prompt. The dialog calls onVerified or onCancel to settle the current
// promise; controller disposal has no automatic settlement. Consumers mount the dialog and
// handle error feedback around the returned action promise.

// These markers distinguish a required challenge from missing TOTP setup.
const STEP_UP_REQUIRED = 'STEP_UP_REQUIRED'
const STEP_UP_TOTP_NOT_ENABLED = 'STEP_UP_TOTP_NOT_ENABLED'

// StepUpCancelledError identifies a user-cancelled verification prompt for caller error
// handling.
export class StepUpCancelledError extends Error {
  readonly code = 'STEP_UP_CANCELLED' // stable cancellation error marker
  // constructor creates the cancellation sentinel with its stable error identity.
  constructor() {
    super('step-up verification cancelled by user')
    this.name = 'StepUpCancelledError'
  }
}

// isStepUpCancelled identifies cancellation errors created by this controller
// implementation.
export function isStepUpCancelled(err: unknown): boolean {
  return err instanceof StepUpCancelledError
}

// ApiError describes optional fields inspected when classifying step-up API failures.
interface ApiError {
  status?: number // optional HTTP response status
  code?: string | number // primary API error marker
  reason?: string // secondary API error marker
  message?: string // optional API error message
}

// markerOf returns the first string code or reason beginning with STEP_UP. Code takes
// precedence over reason; missing or non-string markers produce an empty string for
// unrelated failures.
function markerOf(err: unknown): string {
  const e = (err ?? {}) as ApiError
  const candidates = [e.code, e.reason].map((v) => (typeof v === 'string' ? v : ''))
  return candidates.find((v) => v.startsWith('STEP_UP')) || ''
}

// isStepUpRequired reports whether an API failure requests additional TOTP verification.
export function isStepUpRequired(err: unknown): boolean {
  return markerOf(err) === STEP_UP_REQUIRED
}

// isStepUpBlocked identifies missing TOTP setup, which a retry cannot resolve.
export function isStepUpBlocked(err: unknown): boolean {
  return markerOf(err) === STEP_UP_TOTP_NOT_ENABLED
}

// StepUpController describes the dialog state and operations returned by useStepUp.
export type StepUpController = ReturnType<typeof useStepUp>

// useStepUp creates a dialog controller that retries sensitive actions after verification.
// Consumers mount TotpStepUpDialog with this controller and connect its verification and
// cancellation events. Actions that need verification at the same time share one prompt.
//
// A required action waits for the prompt and retries once after approval.
// Cancellation produces StepUpCancelledError. Other errors propagate directly.
export function useStepUp() {
  const visible = ref(false)
  let resolver: ((ok: boolean) => void) | null = null
  let pendingPrompt: Promise<boolean> | null = null

  // prompt opens the verification dialog and returns its pending decision promise. A call
  // while the dialog is open joins the pending decision.
  function prompt(): Promise<boolean> {
    if (pendingPrompt) return pendingPrompt
    visible.value = true
    pendingPrompt = new Promise<boolean>((resolve) => {
      resolver = resolve
    })
    return pendingPrompt
  }

  // onVerified closes the dialog and resolves the current prompt with approval. It clears
  // the stored resolver after settlement; repeated calls have no pending promise to
  // resolve.
  function onVerified() {
    visible.value = false
    resolver?.(true)
    resolver = null
    pendingPrompt = null
  }

  // onCancel closes the dialog and resolves the current prompt with cancellation. It
  // clears the stored resolver after settlement, leaving the action wrapper to create its
  // cancellation sentinel.
  function onCancel() {
    visible.value = false
    resolver?.(false)
    resolver = null
    pendingPrompt = null
  }

  // run executes a sensitive action and returns its result, prompting when the initial
  // failure requests step-up verification. All other failures propagate unchanged.
  //
  // A required prompt waits for user approval before one retry. Cancellation throws
  // StepUpCancelledError, and the retry's failure propagates directly because it is
  // outside the first attempt's catch.
  async function run<T>(action: () => Promise<T>): Promise<T> {
    try {
      return await action()
    } catch (err) {
      if (!isStepUpRequired(err)) {
        throw err
      }
      const ok = await prompt()
      if (!ok) {
        throw new StepUpCancelledError()
      }

      // After verification, retry once outside the initial attempt's catch so repeated
      // authorization failures return to the caller.
      return await action()
    }
  }

  return {
    visible,
    prompt,
    onVerified,
    onCancel,
    run,
  }
}
