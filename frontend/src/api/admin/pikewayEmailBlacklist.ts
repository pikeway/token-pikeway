import { apiClient } from '../client'

/** pikewayEmailBlacklist.ts separates policy persistence, account previews and explicit disabling. */

/** RegistrationEmailBlacklist contains the private list and its entry limit. */
export interface RegistrationEmailBlacklist {
  emails: string[] // Saved complete mailbox addresses.
  max: number // Maximum supported entry count.
}

/** UpdateRegistrationEmailBlacklistResponse identifies newly saved entries. */
export interface UpdateRegistrationEmailBlacklistResponse extends RegistrationEmailBlacklist {
  added: string[] // Newly added addresses for a separate account preview.
}

/** getRegistrationEmailBlacklist reads the dedicated private setting. */
export async function getRegistrationEmailBlacklist(): Promise<RegistrationEmailBlacklist> {
  const { data } = await apiClient.get<RegistrationEmailBlacklist>(
    '/admin/settings/registration-email-blacklist',
  )
  return data
}

/** updateRegistrationEmailBlacklist replaces policy without disabling accounts. */
export async function updateRegistrationEmailBlacklist(
  emails: string[],
): Promise<UpdateRegistrationEmailBlacklistResponse> {
  const { data } = await apiClient.put<UpdateRegistrationEmailBlacklistResponse>(
    '/admin/settings/registration-email-blacklist',
    { emails },
  )
  return data
}

/** BlacklistedEmailUser is a matching active ordinary account preview. */
export interface BlacklistedEmailUser {
  id: number // Account identifier.
  email: string // Stored mailbox address.
  username: string // Display name.
}

/** findBlacklistedEmailUsers previews alias matches without changing accounts. */
export async function findBlacklistedEmailUsers(
  emails: string[],
): Promise<{ items: BlacklistedEmailUser[] }> {
  const { data } = await apiClient.post<{ items: BlacklistedEmailUser[] }>(
    '/admin/users/blacklist-matches',
    { emails },
  )
  return data
}

/** batchDisable submits a separate, explicitly confirmed account mutation. */
export async function batchDisable(userIds: number[]): Promise<{ affected: number }> {
  const { data } = await apiClient.post<{ affected: number }>('/admin/users/batch-disable', {
    user_ids: userIds,
    confirm: true,
  })
  return data
}

export const pikewayEmailBlacklistAPI = {
  getRegistrationEmailBlacklist,
  updateRegistrationEmailBlacklist,
  findBlacklistedEmailUsers,
  batchDisable,
}
