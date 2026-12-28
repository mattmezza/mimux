// SPDX-License-Identifier: AGPL-3.0-only
export const field = 'block w-full min-w-0 rounded-md border border-zinc-700 bg-zinc-800 px-3 py-2 text-sm text-zinc-100 focus:border-indigo-500 focus:outline-none disabled:opacity-50'
export const button = 'inline-flex min-h-9 items-center justify-center gap-1.5 rounded-md border border-zinc-700 bg-zinc-800 px-3 py-1.5 text-sm font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50'
export const primary = 'inline-flex min-h-9 items-center justify-center gap-1.5 rounded-md bg-indigo-600 px-3 py-1.5 text-sm font-semibold text-white hover:bg-indigo-500 disabled:opacity-50'
export const link = 'text-sm font-medium text-indigo-300 hover:underline'
export const card = 'space-y-3 rounded-xl border border-zinc-800 p-4'
export const row = 'flex flex-wrap items-center justify-between gap-2 border-b border-zinc-800 py-3 last:border-b-0'
export const errorClass = 'rounded-md border border-red-500/30 bg-red-500/10 px-3 py-2 text-sm text-red-300'
export const options = (values) => values.map(([ID, Label]) => ({ ID, Label }))
export const hasDate = (date) => date && !date.startsWith('0001-')
export const dateLabel = (date) => hasDate(date) ? new Date(date).toLocaleString() : '—'
export const formParams = (form) => new URLSearchParams(new FormData(form))
