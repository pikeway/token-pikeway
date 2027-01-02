/** pikewayLoopGuard.ts labels the switch that stops looping replies and repeated tool calls. */
export default {
  pikewayLoopGuard: {
    title: 'Stop looping replies',
    description: 'Applies to new requests of every group.',
    label: 'Stop looping replies and repeated tool calls',
    hint: 'A reply that keeps repeating the same content ends with an error that says why. When one tool call returns the same result 8 times in a row, the model is told so. If it repeats the call again, the turn ends without an upstream request or a charge.',
    loadError: 'Could not read this setting.',
    saveError: 'Could not save this setting.',
  },
}
