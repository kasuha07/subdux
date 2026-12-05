import { useEffect, useState } from "react"
import { useTranslation } from "react-i18next"
import { KeyRound, Plus, Trash2 } from "lucide-react"
import { CopyButton } from "@/components/copy-button"

import { Button } from "@/components/ui/button"
import { Tooltip } from "@/components/ui/tooltip"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Skeleton } from "@/components/ui/skeleton"
import { TabsContent } from "@/components/ui/tabs"
import ReauthDialog from "@/features/admin/reauth-dialog"
import { api } from "@/lib/api"
import type { APIKey, CreateAPIKeyResponse } from "@/types"
import MCPOAuthConnections from "./mcp-oauth-connections"

interface SettingsAPIKeyTabProps {
  active: boolean
}

export default function SettingsAPIKeyTab({ active }: SettingsAPIKeyTabProps) {
  const { t } = useTranslation()
  const [keys, setKeys] = useState<APIKey[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)
  const [reauthOpen, setReauthOpen] = useState(false)
  const [name, setName] = useState("")
  const [keyKind, setKeyKind] = useState<"mcp_client" | "api_integration">("mcp_client")
  const [scopeMode, setScopeMode] = useState<"read" | "read_write">("read")
  const [creating, setCreating] = useState(false)
  const [newKey, setNewKey] = useState<string | null>(null)
  const [newKeyKind, setNewKeyKind] = useState<"mcp_client" | "api_integration">("mcp_client")
  const [deletingId, setDeletingId] = useState<number | null>(null)
  const [deleteReauthId, setDeleteReauthId] = useState<number | null>(null)
  const [mcpEnabled, setMCPEnabled] = useState(false)

  useEffect(() => {
    if (!active) return

    let cancelled = false
    api
      .get<APIKey[]>("/api-keys")
      .then((list) => {
        if (!cancelled) setKeys(list)
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    api
      .get<{ mcp_enabled: boolean }>("/site-info")
      .then((info) => {
        if (!cancelled) setMCPEnabled(info?.mcp_enabled ?? false)
      })
      .catch(() => {
        if (!cancelled) setMCPEnabled(false)
      })
    return () => {
      cancelled = true
    }
  }, [active])

  function handleCreate() {
    if (!name.trim() || reauthOpen) return
    setReauthOpen(true)
  }

  async function createWithTicket(reauthTicket: string) {
    if (!name.trim()) return
    setCreating(true)
    try {
      const resp = await api.post<CreateAPIKeyResponse>(
        "/api-keys",
        {
          name: name.trim(),
          key_kind: keyKind,
          scopes: scopeMode === "read_write" ? ["read", "write"] : ["read"],
        },
        { headers: { "X-Reauth-Ticket": reauthTicket }, errorHandling: "toast" }
      )
      setNewKey(resp.key)
      setNewKeyKind(resp.api_key.key_kind)
      setKeys((prev) => [resp.api_key, ...prev])
      setName("")
    } catch {
      // error toast handled by api helper
    } finally {
      setCreating(false)
    }
  }

  function handleDelete(id: number) {
    if (!confirm(t("settings.apiKeys.deleteConfirm"))) return
    setDeleteReauthId(id)
  }

  async function deleteWithTicket(reauthTicket: string) {
    if (deleteReauthId === null) return
    const id = deleteReauthId
    setDeletingId(id)
    try {
      await api.delete(`/api-keys/${id}`, {
        headers: { "X-Reauth-Ticket": reauthTicket },
        errorHandling: "toast",
      })
      setKeys((prev) => prev.filter((k) => k.id !== id))
      setDeleteReauthId(null)
    } catch {
      // error toast handled by api helper
    } finally {
      setDeletingId(null)
    }
  }


  function handleDialogClose(open: boolean) {
    setCreateOpen(open)
    if (!open) {
      setReauthOpen(false)
      setNewKey(null)
      setName("")
      setKeyKind("mcp_client")
      setScopeMode("read")
      setNewKeyKind("mcp_client")
    }
  }

  function formatDate(dateStr: string | null) {
    if (!dateStr) return t("settings.apiKeys.never")
    return new Date(dateStr).toLocaleDateString()
  }

  function getMCPConfig(key: string) {
    const origin = typeof window === "undefined" ? "" : window.location.origin
    return JSON.stringify(
      {
        mcpServers: {
          subdux: {
            type: "http",
            url: `${origin}/mcp`,
            headers: {
              "X-API-Key": key,
              "Content-Type": "application/json",
              Accept: "application/json",
            },
          },
        },
      },
      null,
      2
    )
  }

  function formatKind(kind: APIKey["key_kind"]) {
    return kind === "mcp_client"
      ? t("settings.apiKeys.kindMCP")
      : t("settings.apiKeys.kindAPI")
  }

  function formatScopes(scopes: string[]) {
    return scopes.includes("write")
      ? t("settings.apiKeys.scopeReadWrite")
      : t("settings.apiKeys.scopeReadOnly")
  }

  return (
    <TabsContent value="apikey" className="settings-tab-content">
      <div className="space-y-6">
        <MCPOAuthConnections active={active} />
        <Separator />
        <div className="space-y-4">
        <div className="flex items-start justify-between">
          <div>
            <h2 className="text-base font-semibold tracking-tight select-none">
              {t("settings.apiKeys.title")}
            </h2>
            <p className="mt-0.5 text-sm text-muted-foreground">
              {t("settings.apiKeys.description")}
            </p>
          </div>
          <Dialog open={createOpen} onOpenChange={handleDialogClose}>
            <DialogTrigger asChild>
              <Button size="sm" className="gap-1.5">
                <Plus className="size-4" />
                {t("settings.apiKeys.create")}
              </Button>
            </DialogTrigger>
            <DialogContent className="w-[calc(100vw-2rem)] max-w-md min-w-0 overflow-hidden">
              <DialogHeader>
                <DialogTitle>{t("settings.apiKeys.create")}</DialogTitle>
                <DialogDescription className="sr-only">
                  {newKey
                    ? t("settings.apiKeys.dialogDescriptionCreated")
                    : t("settings.apiKeys.dialogDescriptionCreate")}
                </DialogDescription>
              </DialogHeader>
              {newKey ? (
                <div className="min-w-0 max-w-full space-y-3">
                  <div className="min-w-0 max-w-full rounded-md bg-amber-500/10 px-3 py-2 text-sm break-words text-amber-700 dark:text-amber-400">
                    {t("settings.apiKeys.copyWarning")}
                  </div>
                  <div className="min-w-0 max-w-full space-y-2">
                    <Label>{t("settings.apiKeys.key")}</Label>
                    <div className="relative min-w-0 max-w-full">
                      <code className="block min-w-0 max-w-full rounded-md border bg-muted px-3 py-2 pr-12 text-xs break-all">
                        {newKey}
                      </code>
                      <CopyButton
                        text={newKey}
                        className="absolute top-2 right-2"
                        variant="outline"
                        size="icon-sm"
                        successToast={t("settings.apiKeys.copied")}
                      />
                    </div>
                  </div>
                  {newKeyKind === "api_integration" && (
                    <div className="min-w-0 max-w-full space-y-2">
                      <Label>{t("settings.apiKeys.usage")}</Label>
                      <p className="min-w-0 max-w-full text-sm break-words text-muted-foreground">
                        {t("settings.apiKeys.usageDescription")}
                      </p>
                      <code className="block min-w-0 max-w-full rounded-md border bg-muted px-3 py-2 text-xs break-all">
                        X-API-Key: {newKey}
                      </code>
                    </div>
                  )}
                  {newKeyKind === "mcp_client" && mcpEnabled ? (
                    <div className="min-w-0 max-w-full space-y-2">
                      <Label>{t("settings.apiKeys.mcpUsage")}</Label>
                      <p className="min-w-0 max-w-full text-sm break-words text-muted-foreground">
                        {t("settings.apiKeys.mcpUsageDescription")}
                      </p>
                      <div className="relative min-w-0 max-w-full">
                        <code className="block min-w-0 max-w-full rounded-md border bg-muted px-3 py-2 pr-12 text-xs break-all whitespace-pre-wrap">
                          {getMCPConfig(newKey)}
                        </code>
                        <CopyButton
                          text={getMCPConfig(newKey)}
                          className="absolute top-2 right-2"
                          variant="outline"
                          size="icon-sm"
                          successToast={t("settings.apiKeys.copied")}
                        />
                      </div>
                    </div>
                  ) : newKeyKind === "mcp_client" ? (
                    <div className="min-w-0 max-w-full rounded-md border border-dashed px-3 py-2 text-sm break-words text-muted-foreground">
                      {t("settings.apiKeys.mcpDisabled")}
                    </div>
                  ) : null}
                </div>
              ) : (
                <form
                  onSubmit={(e) => {
                    e.preventDefault()
                    handleCreate()
                  }}
                  className="space-y-4"
                >
                  <div className="space-y-2">
                    <Label htmlFor="api-key-name">{t("settings.apiKeys.name")}</Label>
                    <Input
                      id="api-key-name"
                      placeholder={t("settings.apiKeys.namePlaceholder")}
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      maxLength={100}
                      required
                    />
                  </div>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="space-y-2">
                      <Label htmlFor="api-key-kind">{t("settings.apiKeys.kind")}</Label>
                      <Select
                        value={keyKind}
                        onValueChange={(value) => setKeyKind(value as "mcp_client" | "api_integration")}
                      >
                        <SelectTrigger id="api-key-kind">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="mcp_client">{t("settings.apiKeys.kindMCP")}</SelectItem>
                          <SelectItem value="api_integration">{t("settings.apiKeys.kindAPI")}</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className="space-y-2">
                      <Label htmlFor="api-key-scope">{t("settings.apiKeys.permission")}</Label>
                      <Select
                        value={scopeMode}
                        onValueChange={(value) => setScopeMode(value as "read" | "read_write")}
                      >
                        <SelectTrigger id="api-key-scope">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="read">{t("settings.apiKeys.scopeReadOnly")}</SelectItem>
                          <SelectItem value="read_write">{t("settings.apiKeys.scopeReadWrite")}</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                  </div>
                  <Button size="sm" type="submit" disabled={creating || reauthOpen || !name.trim()}>
                    {creating ? t("settings.apiKeys.creating") : t("settings.apiKeys.create")}
                  </Button>
                </form>
              )}
            </DialogContent>
          </Dialog>
        </div>

        <ReauthDialog
          operation="create_api_key"
          open={reauthOpen}
          onOpenChange={setReauthOpen}
          onVerified={createWithTicket}
          title={t("settings.apiKeys.reauth.title")}
          description={t("settings.apiKeys.reauth.description")}
          layer="stacked"
        />
        <ReauthDialog
          operation="delete_api_key"
          open={deleteReauthId !== null}
          onOpenChange={(open) => {
            if (!open) {
              setDeleteReauthId(null)
            }
          }}
          onVerified={deleteWithTicket}
          title={t("settings.apiKeys.deleteReauth.title")}
          description={t("settings.apiKeys.deleteReauth.description")}
          confirmVariant="destructive"
        />

        <Separator />

        {loading && keys.length === 0 && (
          <div className="space-y-2">
            {Array.from({ length: 3 }).map((_, i) => (
              <div
                key={i}
                className="flex items-center justify-between rounded-md border bg-card px-3 py-2.5 skeleton-shimmer subscription-card-enter"
                style={{ "--card-delay": `${i * 45}ms` } as React.CSSProperties}
              >
                <div className="space-y-1.5 min-w-0 flex-1">
                  <Skeleton className="h-4 w-32" />
                  <div className="flex gap-2">
                    <Skeleton className="h-3 w-28" />
                    <Skeleton className="h-4 w-16 rounded-full" />
                  </div>
                </div>
                <Skeleton className="size-8 rounded-md" />
              </div>
            ))}
          </div>
        )}

        {!loading && keys.length === 0 && (
          <div className="py-8 text-center">
            <KeyRound className="mx-auto size-8 text-muted-foreground/50" />
            <p className="mt-2 text-sm font-medium text-muted-foreground">
              {t("settings.apiKeys.empty")}
            </p>
            <p className="mt-1 text-xs text-muted-foreground">
              {t("settings.apiKeys.emptyDescription")}
            </p>
          </div>
        )}

        {keys.length > 0 && (
          <div className="space-y-2">
            {keys.map((key) => (
              <div
                key={key.id}
                className="flex items-center justify-between rounded-md border px-3 py-2.5"
              >
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-medium">{key.name}</p>
                  <div className="mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
                    <span>
                      {t("settings.apiKeys.prefix")}: <code>{key.prefix}...</code>
                    </span>
                    <span>
                      {t("settings.apiKeys.kind")}: {formatKind(key.key_kind)}
                    </span>
                    <span>
                      {t("settings.apiKeys.permission")}: {formatScopes(key.scopes)}
                    </span>
                    <span>
                      {t("settings.apiKeys.createdAt")}: {formatDate(key.created_at)}
                    </span>
                    <span>
                      {t("settings.apiKeys.lastUsed")}: {formatDate(key.last_used_at)}
                    </span>
                    {key.expires_at && (
                      <span>
                        {t("settings.apiKeys.expiresAt")}: {formatDate(key.expires_at)}
                      </span>
                    )}
                  </div>
                </div>
                <Tooltip content={t("common.delete")}>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    className="text-destructive hover:text-destructive"
                    disabled={deletingId === key.id || deleteReauthId === key.id}
                    onClick={() => void handleDelete(key.id)}
                    aria-label={t("common.delete")}
                  >
                    <Trash2 className="size-4" />
                  </Button>
                </Tooltip>
              </div>
            ))}
          </div>
        )}
        </div>
      </div>
    </TabsContent>
  )
}
