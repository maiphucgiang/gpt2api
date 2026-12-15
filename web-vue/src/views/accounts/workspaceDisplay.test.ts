import { describe, expect, it } from "vite-plus/test";
import type { Account } from "@/api/accounts";
import { buildAccountDisplayRows, workspaceDisplayName } from "./workspaceDisplay";

function account(id: string, fields: Partial<Account> = {}): Account {
  return {
    id,
    name: id,
    cookie: "",
    snlm0e: "",
    push_id: "",
    enabled: true,
    lanes: [],
    model_ids: { fast: "", thinking: "", pro: "" },
    failure_count: 0,
    success_count: 0,
    last_error: "",
    last_used_at: 0,
    created_at: 0,
    updated_at: 0,
    ...fields,
  };
}

describe("workspace display rows", () => {
  it("places workspace records after their parent and keeps main order", () => {
    const parent = account("parent-1", {
      workspaces: [{
        account_id: "workspace-1",
        plan_type: "free",
        name: null,
        account_user_role: "account-owner",
      }],
    });
    const child = account("workspace-1", {
      account_id: "workspace-1",
      workspace_parent_id: "parent-1",
      quota: 5,
    });
    const other = account("parent-2");
    const rows = buildAccountDisplayRows([parent, child, other]);
    expect(rows.map((row) => row.account.id)).toEqual(["parent-1", "workspace-1", "parent-2"]);
    expect(rows[0].kind).toBe("main");
    expect(rows[0].workspaceRecords.map((item) => item.id)).toEqual(["workspace-1"]);
    expect(rows[1].kind).toBe("workspace");
    expect(rows[1].parent.id).toBe("parent-1");
    expect(rows[1].workspace?.account_id).toBe("workspace-1");
    expect(rows[2].kind).toBe("main");
  });

  it("keeps account order unchanged without workspace records", () => {
    const rows = buildAccountDisplayRows([account("first"), account("second"), account("third")]);
    expect(rows.map((row) => row.account.id)).toEqual(["first", "second", "third"]);
    expect(rows.every((row) => row.kind === "main" && row.workspaceRecords.length === 0)).toBe(true);
  });

  it("omits workspace records whose parent is missing", () => {
    const parent = account("parent-1");
    const orphan = account("workspace-orphan", {
      account_id: "workspace-orphan",
      workspace_parent_id: "missing-parent",
    });
    const rows = buildAccountDisplayRows([parent, orphan]);
    expect(rows.map((row) => row.account.id)).toEqual(["parent-1"]);
  });

  it("resolves workspace display names from metadata and personal workspace fallback", () => {
    const parent = account("parent-1", {
      workspaces: [
        { account_id: "named", plan_type: "team", name: "Team Workspace", account_user_role: "standard-user" },
        { account_id: "personal", plan_type: "free", name: null, account_user_role: "account-owner" },
        { account_id: "other", plan_type: "team", name: "", account_user_role: "standard-user" },
      ],
    });
    expect(workspaceDisplayName(parent, account("named", { account_id: "named" }))).toBe("Team Workspace");
    expect(workspaceDisplayName(parent, account("personal", { account_id: "personal" }))).toBe("个人工作区");
    expect(workspaceDisplayName(parent, account("other", { account_id: "other" }))).toBe("other");
  });
});
