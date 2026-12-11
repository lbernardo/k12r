import { passwordProblem, passwordStrength } from './password'

// The same cases as internal/auth/passwords_test.go.
test.each([
  ['Tr0ub&dX', []],
  ['kT9#mQ2x', []],
  ['correct horse battery', []],
  ['blue7river42x', []],
  ['qT7_xk2LpV-9mZc4Rw8Ns1Ya', []],
  ['xB7!kQ2mZp', ['al', '']],
])('accepts %s', (password, avoid) => {
  expect(passwordProblem(password, avoid)).toBeNull()
})

test.each([
  ['Ab1!xyz', [], /at least 8/],
  ['', [], /at least 8/],
  ['aB3$'.repeat(19), [], /at most 72/],
  ['qwfpgjlu', [], /three of/],
  ['qwfpgj12', [], /three of/],
  ['qwfpgjluyzxcvb', [], /letters with digits/],
  ['aaAA11aa', [], /five different/],
  ['Password1', [], /common/],
  ['P@ssw0rd', [], /common/],
  ['Senha123', [], /common/],
  ['Ab1!Ab1!Ab1!', [], /repeating/],
  ['Abcdef12345', [], /sequences/],
  ['Zyxwvu9876', [], /sequences/],
  ['alice-Rides-9-Bikes', ['alice'], /user name/],
])('refuses %s', (password, avoid, reason) => {
  expect(passwordProblem(password, avoid)).toMatch(reason)
})

describe('passwordStrength', () => {
  it('grades a password as weak, medium or strong', () => {
    expect(passwordStrength('abc')).toBe('weak')
    expect(passwordStrength('password123')).toBe('weak')
    expect(passwordStrength('Tr0ub4dr')).toBe('medium')
    expect(passwordStrength('correct-horse-battery-staple')).toBe('strong')
  })
})
