import { Link } from 'react-router'
import { EmptyState } from '@/ui/EmptyState'

export function NotFound() {
  return (
    <div className="p-6">
      <EmptyState
        title="Page not found"
        body="The address doesn't match any page of the console."
        action={<Link to="/" className="font-medium text-accent hover:underline">Go to the overview</Link>}
      />
    </div>
  )
}
