// pikewayCodexAutoReset.ts is a Pikeway addition: texts of the automatic Codex limit reset.
export default {
  codexAutoReset: {
    enabled: 'Use limit resets automatically',
    hint: 'Uses one reset when the ChatGPT limit is reached. A used reset cannot be returned.',
    help: 'Checked every minute. OpenAI is asked first whether the limit is really reached, and the reset that expires first is used. The next one is used an hour later at the earliest. Paused accounts never use a reset. If the account also pauses by itself at a usage limit, set this value no higher, or it pauses first and never resets.',
    use7d: 'Weekly limit',
    use5h: '5 hour limit',
    percent7d: 'Weekly usage that triggers a reset (%)',
    percent5h: '5 hour usage that triggers a reset (%)',
    beforeExpiry: 'Use a reset that is about to expire',
    beforeExpiryHint: 'Used about 30 minutes before it expires, unless no usage would be reset.',
    invalid: 'Choose at least one option, with values from 1 to 100.',
    last: 'Last check {time}: {status}, {count} left',
    status: {
      available: 'not triggered',
      resetting: 'resetting',
      success: 'reset',
      no_credit: 'no reset available',
      failed: 'not reset',
    },
  },
}
