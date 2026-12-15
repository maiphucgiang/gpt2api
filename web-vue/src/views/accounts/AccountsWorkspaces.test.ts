// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { nextTick } from "vue";
import Accounts from "../Accounts.vue";
import type { Account } from "@/api/accounts";

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  listGroups: vi.fn(),
  disable: vi.fn(),
  enable: vi.fn(),
}));

vi.mock("vue-router", () => ({
  useRouter: () => ({ push: vi.fn() }),
}));

vi.mock("@/composables/useConfirmDialog", () => ({
  useConfirmDialog: () => ({
    ask: vi.fn(async () => true),
    confirm: vi.fn(),
    cancel: vi.fn(),
  }),
}));

vi.mock("@/api/accounts", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/accounts")>();
  return {
    ...actual,
    accountsApi: {
      ...actual.accountsApi,
      list: mocks.list,
      listGroups: mocks.listGroups,
      disable: mocks.disable,
      enable: mocks.enable,
    },
  };
});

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

const parent = account("parent-1", {
  account_id: "parent-workspace",
  type: "team",
  source_type: "chatgpt_web",
  workspaces: [{
    account_id: "child-workspace",
    plan_type: "free",
    name: "个人工作区",
    account_user_role: "account-owner",
  }],
});

const child = account("child-workspace", {
  account_id: "child-workspace",
  workspace_parent_id: "parent-1",
  type: "free",
  source_type: "chatgpt_web",
  quota: 5,
  enabled: true,
  restore_at: Math.floor(Date.parse("2026-12-20T10:00:00Z") / 1000),
});

let wrapper: VueWrapper | undefined;

beforeEach(() => {
  mocks.list.mockResolvedValue({ accounts: [parent, child], total: 2, all_total: 2, page: 1, page_size: 20 });
  mocks.listGroups.mockResolvedValue({ groups: [], proxy_groups: [] });
  mocks.disable.mockResolvedValue({ status: "ok" });
  mocks.enable.mockResolvedValue({ status: "ok" });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.clearAllMocks();
});

describe("accounts table workspace rows", () => {
  it("renders workspace details and disables the record through the existing API", async () => {
    wrapper = mount(Accounts);
    await flushPromises();
    await nextTick();
    const text = wrapper.text();
    expect(text).toContain("工作区");
    expect(text).toContain("个人工作区");
    expect(text).toContain("free / chatgpt_web");
    expect(text).toContain("5");

    const checkbox = wrapper.findAll('tbody input[type="checkbox"]').find((input) => input.attributes("disabled") !== undefined);
    expect(checkbox).toBeDefined();

    const stopButton = wrapper.findAll("button").find((button) => button.text() === "停用");
    expect(stopButton).toBeDefined();
    await stopButton!.trigger("click");
    await flushPromises();
    expect(mocks.disable).toHaveBeenCalledWith("child-workspace");
  });
});
