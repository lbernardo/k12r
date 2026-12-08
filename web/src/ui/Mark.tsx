// Mark is the k12r symbol: three nodes of an access path, the last one lit.
export function Mark({ className = 'size-5' }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" aria-hidden className={className}>
      <path d="M8 16h16" className="stroke-accent" strokeWidth="2.5" strokeLinecap="round" />
      <circle cx="8" cy="16" r="3.5" className="fill-ink" />
      <circle cx="16" cy="16" r="3.5" className="fill-ink" />
      <circle cx="24" cy="16" r="3.5" className="fill-accent" />
    </svg>
  )
}
