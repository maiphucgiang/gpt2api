import { describe, expect, it, vi } from "vite-plus/test";
import { imageTasksApi } from "./imageTasks";

const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
}));

vi.mock("./client", () => ({ default: client }));

describe("image task normalization", () => {
  it("preserves status code and terminal recovery fields", async () => {
    client.get
      .mockResolvedValueOnce({
        items: [
          {
            id: "t1",
            status: "error",
            error: "文本结果已结束",
            error_code: "text_only_completion",
            status_code: 422,
            can_resume_poll: false,
          },
        ],
        missing_ids: [],
      })
      .mockResolvedValueOnce({
        items: [{ id: "t2", status: "queued" }],
        missing_ids: [],
      });

    const terminalResponse = await imageTasksApi.list();
    expect(terminalResponse.items[0].status_code).toBe(422);
    expect(terminalResponse.items[0].error_code).toBe("text_only_completion");
    expect(terminalResponse.items[0].can_resume_poll).toBe(false);

    const ordinaryResponse = await imageTasksApi.list();
    expect(ordinaryResponse.items[0].status_code).toBeUndefined();
  });
});
