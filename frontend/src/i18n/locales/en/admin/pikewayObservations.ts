// pikewayObservations.ts labels retained failure attempts and raw output-speed percentiles.
export default {
  failures: 'Upstream failed attempts',
  failuresHint:
    'Recorded upstream failure attempts, including retries that later succeeded. Excludes final request failures, legacy summaries and token probes. Retention and dropped observations can limit coverage. — means unavailable, not zero.',
  history: 'Daily upstream failed attempts',
  date: 'Date',
  total: 'Selected period',
  today: 'Today',
  unknown: 'Unavailable',
  observed: 'Recorded observations',
  output: 'Per-request output speed (tok/s)',
  outputHint:
    'Exact P5/P10/P50 across completed streaming user attempts with complete usage and positive output tokens. Speed is output tokens / (last useful output − upstream start). Reads raw timings for the entire selected range, never averages hourly percentiles. — means no eligible sample or unavailable query.',
  samples: 'Eligible samples',
}
