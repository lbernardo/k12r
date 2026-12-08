import type { ButtonHTMLAttributes } from 'react'
import { cn } from './cn'

export type Variant = 'primary' | 'secondary' | 'ghost' | 'danger'
export type Size = 'sm' | 'md'

const variants: Record<Variant, string> = {
  primary: 'border-transparent bg-accent text-accent-ink hover:bg-accent/90',
  secondary: 'border-line bg-surface text-ink hover:bg-raised',
  ghost: 'border-transparent bg-transparent text-ink hover:bg-raised',
  danger: 'border-transparent bg-danger text-paper hover:bg-danger/90',
}

export function buttonClass(variant: Variant = 'secondary', size: Size = 'md') {
  return cn(
    'inline-flex shrink-0 items-center justify-center gap-1.5 rounded border font-medium whitespace-nowrap',
    'transition-colors duration-[120ms] disabled:cursor-not-allowed disabled:opacity-50',
    size === 'sm' ? 'h-7 px-2.5 text-xs' : 'h-8 px-3 text-sm',
    variants[variant],
  )
}

type Props = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: Size }

export function Button({ variant, size, className, type = 'button', ...props }: Props) {
  return <button type={type} className={cn(buttonClass(variant, size), className)} {...props} />
}
