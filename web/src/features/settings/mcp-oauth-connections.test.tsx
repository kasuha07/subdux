// @vitest-environment happy-dom
import { act } from "react"
import { createRoot, type Root } from "react-dom/client"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { api } from "@/lib/api"
import MCPOAuthConnections from "./mcp-oauth-connections"

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock("@/lib/api", () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))

vi.mock("@/lib/toast", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock("@/features/admin/reauth-dialog", () => ({
  default: ({
    open,
    operation,
    onVerified,
  }: {
    open: boolean
    operation: string
    onVerified: (ticket: string) => void
  }) =>
    open ? (
      <button
        id="reauth-verify"
        data-operation={operation}
        onClick={() => void onVerified("upgrade-ticket")}
      >
        verify
      </button>
    ) : null,
}))

vi.mock("@/components/ui/select", () => ({
  Select: ({
    value,
    disabled,
    onValueChange,
    children,
  }: {
    value: string
    disabled?: boolean
    onValueChange: (val: string) => void
    children: React.ReactNode
  }) => (
    <select
      data-testid="grant-scope-select"
      value={value}
      disabled={disabled}
      onChange={(e) => onValueChange(e.target.value)}
    >
      {children}
    </select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => (
    <option value={value}>{children}</option>
  ),
}))

describe("MCPOAuthConnections", () => {
  let container: HTMLDivElement
  let root: Root

  const grantReadOnly = {
    id: 1,
    client_id: "sdx_client_read",
    client_name: "Cursor",
    scope: "read",
    expires_at: "2026-12-30T00:00:00Z",
    last_used_at: null,
    created_at: "2026-12-01T00:00:00Z",
  }

  const grantReadWrite = {
    id: 2,
    client_id: "sdx_client_write",
    client_name: "Claude",
    scope: "read write",
    expires_at: "2026-12-30T00:00:00Z",
    last_used_at: "2026-12-05T00:00:00Z",
    created_at: "2026-12-01T00:00:00Z",
  }

  const infoReady = {
    enabled: true,
    configured: true,
    url: "https://subdux.example/mcp",
  }

  beforeEach(() => {
    vi.resetAllMocks()
    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
    container = document.createElement("div")
    document.body.appendChild(container)
    root = createRoot(container)
  })

  afterEach(async () => {
    await act(async () => root.unmount())
    container.remove()
  })

  async function renderActive(grants = [grantReadOnly, grantReadWrite], info = infoReady) {
    vi.mocked(api.get).mockImplementation((path: string) => {
      if (path === "/mcp/oauth/grants") return Promise.resolve(grants)
      if (path === "/mcp/oauth/info") return Promise.resolve(info)
      return Promise.reject(new Error(`unexpected GET ${path}`))
    })
    await act(async () => root.render(<MCPOAuthConnections active={true} />))
  }

  it("renders endpoint status, upgrades read-only via reauth, and downgrades read-write directly", async () => {
    await renderActive()

    expect(container.textContent).toContain("https://subdux.example/mcp")
    expect(container.textContent).toContain("Cursor")
    expect(container.textContent).toContain("Claude")

    const selects = container.querySelectorAll<HTMLSelectElement>('[data-testid="grant-scope-select"]')
    expect(selects).toHaveLength(2)
    expect(selects[0].value).toBe("read")
    expect(selects[1].value).toBe("read_write")

    // Upgrading Cursor from read-only -> read-write opens ReauthDialog for update_mcp_oauth_grant.
    vi.mocked(api.put).mockResolvedValueOnce({ ...grantReadOnly, scope: "read write" })
    await act(async () => {
      selects[0].value = "read_write"
      selects[0].dispatchEvent(new Event("change", { bubbles: true }))
    })
    expect(api.put).not.toHaveBeenCalled()
    const verifyBtn = container.querySelector<HTMLButtonElement>("#reauth-verify")
    expect(verifyBtn?.getAttribute("data-operation")).toBe("update_mcp_oauth_grant")

    await act(async () => verifyBtn?.click())
    expect(api.put).toHaveBeenCalledWith(
      "/mcp/oauth/grants/1",
      { allow_write: true },
      { headers: { "X-Reauth-Ticket": "upgrade-ticket" }, errorHandling: "toast" },
    )

    // Downgrading Claude from read-write -> read-only proceeds directly without step-up.
    vi.mocked(api.put).mockResolvedValueOnce({ ...grantReadWrite, scope: "read" })
    await act(async () => {
      selects[1].value = "read"
      selects[1].dispatchEvent(new Event("change", { bubbles: true }))
    })
    expect(container.querySelector("#reauth-verify")).toBeNull()
    expect(api.put).toHaveBeenCalledWith(
      "/mcp/oauth/grants/2",
      { allow_write: false },
      { headers: undefined, errorHandling: "toast" },
    )
  })

  it("confirms revocation through dialog and removes revoked grant", async () => {
    await renderActive([grantReadOnly])
    vi.mocked(api.delete).mockResolvedValueOnce(undefined)

    const revokeIconBtn = container.querySelector<HTMLButtonElement>('button[aria-label="settings.mcpOAuth.revoke"]')
    expect(revokeIconBtn).not.toBeNull()
    await act(async () => revokeIconBtn?.click())
    expect(api.delete).not.toHaveBeenCalled()

    const confirmBtn = Array.from(document.body.querySelectorAll("button")).find(
      (btn) => btn.textContent === "settings.mcpOAuth.revoke",
    )
    expect(confirmBtn).not.toBeNull()
    await act(async () => confirmBtn?.click())

    expect(api.delete).toHaveBeenCalledWith("/mcp/oauth/grants/1", { errorHandling: "toast" })
    expect(container.textContent).not.toContain("Cursor")
  })
})
