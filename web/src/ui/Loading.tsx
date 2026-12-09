export function Loading({ label = 'Loading…' }: { label?: string }) {
  return (
    <p role="status" className="px-4 py-6 text-muted">
      {label}
    </p>
  )
}

export function FullPageLoading() {
  return (
    <div className="grid min-h-screen place-items-center">
      <Loading />
    </div>
  )
}
