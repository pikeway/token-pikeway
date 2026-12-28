// pikewayAccountRpm.ts is a Pikeway addition: texts of the provider RPM limit field.
export default {
  pikewayAccountRpm: {
    label: 'RPM limit',
    hint: 'The most requests this provider sends upstream per minute; failures and retries count. At the limit, requests move to the next provider in the group.',
    placeholder: 'Empty means no limit',
  },
}
