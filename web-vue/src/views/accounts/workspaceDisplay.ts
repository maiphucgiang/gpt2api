import type { Account, AccountWorkspace } from '@/api/accounts'

export type AccountDisplayRow = {
  key: string
  kind: 'main' | 'workspace'
  account: Account
  parent: Account
  workspace?: AccountWorkspace
  workspaceRecords: Account[]
}

function cleanString(value: unknown): string {
  return String(value ?? '').trim()
}

export function isWorkspaceAccount(account: Account): boolean {
  return Boolean(cleanString(account.workspace_parent_id))
}

export function findAccountWorkspace(parent: Account | undefined, account: Account): AccountWorkspace | undefined {
  if (!parent || !Array.isArray(parent.workspaces)) return undefined
  const accountId = cleanString(account.account_id) || cleanString(account.id)
  return parent.workspaces.find((workspace) => cleanString(workspace.account_id) === accountId)
}

export function workspaceDisplayName(parent: Account | undefined, account: Account): string {
  const workspace = findAccountWorkspace(parent, account)
  const name = cleanString(workspace?.name)
  if (name) return name
  const planType = cleanString(workspace?.plan_type).toLowerCase()
  const accountRole = cleanString(workspace?.account_user_role).toLowerCase()
  if (planType === 'free' && accountRole === 'account-owner') return '个人工作区'
  return cleanString(workspace?.account_id) || cleanString(account.account_id) || cleanString(account.id)
}

export function buildAccountDisplayRows(accounts: readonly Account[]): AccountDisplayRow[] {
  const mainAccounts = accounts.filter((account) => !isWorkspaceAccount(account))
  const mainById = new Map(mainAccounts.map((account) => [account.id, account]))
  const childrenByParent = new Map<string, Account[]>()
  for (const account of accounts) {
    const parentId = cleanString(account.workspace_parent_id)
    if (!parentId || !mainById.has(parentId)) continue
    const children = childrenByParent.get(parentId) || []
    children.push(account)
    childrenByParent.set(parentId, children)
  }
  const rows: AccountDisplayRow[] = []
  for (const main of mainAccounts) {
    const workspaceRecords = childrenByParent.get(main.id) || []
    rows.push({
      key: `main:${main.id}`,
      kind: 'main',
      account: main,
      parent: main,
      workspaceRecords,
    })
    for (const workspaceAccount of workspaceRecords) {
      rows.push({
        key: `workspace:${workspaceAccount.id}`,
        kind: 'workspace',
        account: workspaceAccount,
        parent: main,
        workspace: findAccountWorkspace(main, workspaceAccount),
        workspaceRecords: [],
      })
    }
  }
  return rows
}
