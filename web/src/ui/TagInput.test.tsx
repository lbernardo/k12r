import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { addTags, TagInput } from './TagInput'

const noUpper = (v: string) => (v === v.toLowerCase() ? null : `"${v}" must be lowercase.`)

test('addTags splits, trims and drops duplicates', () => {
  expect(addTags(['a'], ' b, a  c,')).toEqual({ tags: ['a', 'b', 'c'], rest: '', error: null })
})

test('addTags stops at the first invalid value and keeps it as text', () => {
  expect(addTags([], 'ok Bad later', noUpper)).toEqual({ tags: ['ok'], rest: 'Bad later', error: '"Bad" must be lowercase.' })
})

function Harness() {
  const [tags, setTags] = useState<string[]>(['dev'])
  return (
    <>
      <label htmlFor="t">Clusters</label>
      <TagInput id="t" value={tags} onChange={setTags} validate={noUpper} />
      <output>{tags.join('|')}</output>
    </>
  )
}

test('adds with Enter or comma, removes with Backspace or the remove button', async () => {
  const user = userEvent.setup()
  render(<Harness />)
  const input = screen.getByLabelText('Clusters')
  await user.type(input, 'staging,prod{Enter}')
  expect(screen.getByRole('status')).toHaveTextContent('dev|staging|prod')

  await user.type(input, '{Backspace}')
  expect(screen.getByRole('status')).toHaveTextContent('dev|staging')

  await user.click(screen.getByRole('button', { name: 'Remove dev' }))
  expect(screen.getByRole('status')).toHaveTextContent('staging')

  await user.type(input, 'Prod{Enter}')
  expect(screen.getByRole('alert')).toHaveTextContent('"Prod" must be lowercase.')
  expect(input).toHaveValue('Prod')
})

function Picker({ warn }: { warn?: string }) {
  const [tags, setTags] = useState<string[]>([])
  return (
    <>
      <label htmlFor="p">Clusters by name</label>
      <TagInput id="p" value={tags} onChange={setTags} suggestions={['dev', 'prod-us', 'staging']} warnUnknown={warn} />
      <output>{tags.join('|')}</output>
    </>
  )
}

test('lists the existing values on focus, narrows them as you type and picks one', async () => {
  const user = userEvent.setup()
  render(<Picker />)
  await user.click(screen.getByLabelText('Clusters by name'))
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['dev', 'prod-us', 'staging'])

  await user.type(screen.getByLabelText('Clusters by name'), 'prod')
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['prod-us'])
  await user.click(screen.getByRole('option', { name: 'prod-us' }))
  expect(screen.getByRole('status')).toHaveTextContent('prod-us')
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['dev', 'staging'])
})

test('picks the highlighted option with the arrow keys and Enter', async () => {
  const user = userEvent.setup()
  render(<Picker />)
  await user.click(screen.getByLabelText('Clusters by name'))
  await user.keyboard('{ArrowDown}{ArrowDown}{Enter}')
  expect(screen.getByRole('status')).toHaveTextContent('prod-us')
})

test('allows a value that does not exist yet, and says so', async () => {
  const user = userEvent.setup()
  render(<Picker warn="cluster" />)
  await user.type(screen.getByLabelText('Clusters by name'), 'qa{Enter}')
  expect(screen.getByRole('status')).toHaveTextContent('qa')
  expect(screen.getByText(/qa is not an existing cluster/)).toBeInTheDocument()
})
