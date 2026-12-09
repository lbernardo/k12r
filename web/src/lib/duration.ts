const unit = { h: 3_600_000, m: 60_000, s: 1_000 } as const

// parseDuration reads "30m", "2h", "1h30m" or a Go duration such as "2h0m0s"
// and returns milliseconds, or null when it is not a positive duration.
export function parseDuration(input: string): number | null {
  const s = input.trim().toLowerCase()
  if (!/^(\d+(\.\d+)?[hms])+$/.test(s)) return null
  let ms = 0
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)([hms])/g)) ms += parseFloat(m[1]!) * unit[m[2] as keyof typeof unit]
  return ms > 0 ? ms : null
}

export function formatDuration(ms: number): string {
  const total = Math.round(ms / 1000)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  return [h && `${h}h`, m && `${m}m`, s && `${s}s`].filter(Boolean).join(' ') || '0s'
}

// prettyDuration shows a Go duration ("2h0m0s") the way people write it ("2h").
export function prettyDuration(goDuration: string): string {
  const ms = parseDuration(goDuration)
  return ms === null ? goDuration : formatDuration(ms)
}
