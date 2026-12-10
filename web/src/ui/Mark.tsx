// Mark is the k12r symbol: a k made of an access path. The trunk branches and
// the granted branch is lit; the other one is dimmed.
export function Mark({ className = 'size-5' }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden className={className}>
      <g fill="none" strokeWidth="6" strokeLinecap="round">
        <path d="M17 10V54" className="stroke-ink" />
        <path d="M17 32 45 52" className="stroke-ink opacity-30" />
        <path d="M17 32 45 12" className="stroke-accent" />
      </g>
      <circle cx="17" cy="32" r="6.5" className="fill-ink" />
      <circle cx="45" cy="52" r="5.5" className="fill-ink opacity-30" />
      <circle cx="45" cy="12" r="6.5" className="fill-accent" />
    </svg>
  )
}
