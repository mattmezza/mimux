// SPDX-License-Identifier: AGPL-3.0-only
export const fullTime = value => new Date(value).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'})
export const hasSyncTime = value => value && !value.startsWith('0001')
export function relativeTime(value) {
  const date = new Date(value)
  const minutes = Math.floor((Date.now() - date) / 60000)
  if (minutes < 1) return 'now'
  if (minutes < 60) return `${minutes}m`
  if (minutes < 1440) return `${Math.floor(minutes / 60)}h`
  if (minutes < 7 * 1440) return `${Math.floor(minutes / 1440)}d`
  return date.toLocaleDateString(undefined, {month: 'short', day: 'numeric', ...(date.getFullYear() !== new Date().getFullYear() && {year: 'numeric'})})
}
