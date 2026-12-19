import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { runCli } from '../checks/check-ui-governance.ts'

export {
  checkI18nParity,
  checkSourceFile,
  runGovernanceChecks,
  type GovernanceRuleId,
  type GovernanceViolation,
} from '../checks/check-ui-governance.ts'

const isMain =
  typeof process !== 'undefined' &&
  Boolean(process.argv[1]) &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)

if (isMain) {
  const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
  void runCli(frontendRoot)
}
