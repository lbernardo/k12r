import { msg } from './index'

/**
 * Texts that come from the server or from a value in the code and are translated
 * where they are shown, so they never appear as a literal in a t() call.
 */
export const sharedTexts = [
  // Cluster phases and request states
  msg('Connected'), msg('Disconnected'), msg('Pending'), msg('Approved'), msg('Denied'), msg('Expired'), msg('Revoked'),
  // Kinds of things a tag field can warn about
  msg('cluster'), msg('user'), msg('group'), msg('permission'),
  // Permission names for the grants a role maps to
  msg('It needs the admin role. Ask an administrator if you need access.'),
  msg('It needs the admin or viewer role. Ask an administrator if you need access.'),
]
