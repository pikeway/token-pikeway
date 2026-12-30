/** pikewayRiskExceptions.ts explains administrator-owned local policy exceptions. */
export default {
  title: 'Local risk policy user exceptions',
  hint: 'Enter user IDs separated by commas or whitespace (up to 16,384 bytes). Empty keeps the existing policy. Exceptions apply to the authenticated actor, including the team member, and retain risk evidence without local moderation blocks, session blocks, automatic penalties or notices. Removing a user never counts exception records retroactively. Upstream authentication and content refusals still apply; refused requests are never retried because of this list.',
}
