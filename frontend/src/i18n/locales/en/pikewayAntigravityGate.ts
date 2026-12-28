// pikewayAntigravityGate.ts is a Pikeway addition: texts of the Antigravity-only groups.
export default {
  antigravityGate: {
    column: 'Antigravity only',
    columnHint:
      'Only the official Antigravity client (Enterprise Gateway mode) may use this group. "Log" blocks nothing and writes requests that do not match to the server log.',
    off: 'Off',
    log: 'Log',
    block: 'Block',
    saved: {
      off: 'Client restriction turned off',
      log: 'Now logging only',
      block: 'Blocking on: other clients get 403',
    },
  },
}
