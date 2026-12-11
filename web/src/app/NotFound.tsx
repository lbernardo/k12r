import { Link } from 'react-router'
import { EmptyState } from '@/ui/EmptyState'
import { t } from '@/i18n'

export function NotFound() {
  return (
    <div className="p-6">
      <EmptyState
        title={t('Page not found')}
        body={t("The address doesn't match any page of the console.")}
        action={<Link to="/" className="font-medium text-accent hover:underline">{t('Go to the overview')}</Link>}
      />
    </div>
  )
}
