import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError } from '@/lib/api'
import { ConfirmDialog } from './ConfirmDialog'

function setup(onConfirm: () => Promise<unknown>) {
  const onOpenChange = vi.fn()
  render(
    <ConfirmDialog
      open
      onOpenChange={onOpenChange}
      title="Delete cluster dev"
      body="Users lose access to dev right away."
      confirmText="dev"
      actionLabel="Delete cluster"
      onConfirm={onConfirm}
    />,
  )
  return { onOpenChange, user: userEvent.setup() }
}

test('requires typing the name before acting', async () => {
  const onConfirm = vi.fn().mockResolvedValue(undefined)
  const { onOpenChange, user } = setup(onConfirm)
  const action = screen.getByRole('button', { name: 'Delete cluster' })
  expect(action).toBeDisabled()

  await user.type(screen.getByLabelText(/to confirm/), 'de')
  expect(action).toBeDisabled()
  await user.type(screen.getByLabelText(/to confirm/), 'v')
  expect(action).toBeEnabled()

  await user.click(action)
  expect(onConfirm).toHaveBeenCalledOnce()
  expect(onOpenChange).toHaveBeenCalledWith(false)
})

test('stays open and shows the error when the action fails', async () => {
  const onConfirm = vi.fn().mockRejectedValue(new ApiError(409, 'conflict', 'The cluster changed; reload and try again.'))
  const { onOpenChange, user } = setup(onConfirm)
  await user.type(screen.getByLabelText(/to confirm/), 'dev{Enter}')
  expect(await screen.findByRole('alert')).toHaveTextContent('The cluster changed; reload and try again.')
  expect(onOpenChange).not.toHaveBeenCalledWith(false)
})
