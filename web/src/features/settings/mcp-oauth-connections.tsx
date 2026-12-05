import { useCallback, useEffect, useMemo, useState } from "react"
import { useTranslation } from "react-i18next"
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  Eye,
  Link2,
  Pencil,
  RefreshCw,
  ShieldCheck,
  Unplug,
} from "lucide-react"
import { CopyButton } from "@/components/copy-button"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Tooltip } from "@/components/ui/tooltip"
import ReauthDialog from "@/features/admin/reauth-dialog"
import { api } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { MCPOAuthGrant, MCPOAuthInfo } from "@/types"

type OAuthState = [MCPOAuthGrant[], MCPOAuthInfo]

function requestOAuthState(): Promise<OAuthState> {
  return Promise.all([
    api.get<MCPOAuthGrant[]>("/mcp/oauth/grants"),
    api.get<MCPOAuthInfo>("/mcp/oauth/info"),
  ])
}

function grantHasWrite(grant: MCPOAuthGrant): boolean {
  return grant.scope.split(/\s+/).includes("write")
}

export default function MCPOAuthConnections({ active }: { active: boolean }) {
  const { t } = useTranslation()
  const [grants, setGrants] = useState<MCPOAuthGrant[]>([])
  const [info, setInfo] = useState<MCPOAuthInfo | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState(false)
  const [updatingId, setUpdatingId] = useState<number | null>(null)
  const [escalateTarget, setEscalateTarget] = useState<MCPOAuthGrant | null>(null)
  const [revokeTarget, setRevokeTarget] = useState<MCPOAuthGrant | null>(null)
  const [revoking, setRevoking] = useState(false)

  const dateFormatter = useMemo(
    () => new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }),
    [],
  )

  const formatDateTime = useCallback(
    (value: string | null) => {
      if (!value) return t("settings.apiKeys.never")
      const date = new Date(value)
      if (Number.isNaN(date.getTime())) return value
      return dateFormatter.format(date)
    },
    [dateFormatter, t],
  )

  const applyResult = useCallback(([connections, config]: OAuthState) => {
    setGrants(connections ?? [])
    setInfo(config)
    setError(false)
  }, [])

  const load = useCallback(
    async (isManualRefresh = false) => {
      if (isManualRefresh) {
        setRefreshing(true)
      } else {
        setLoading(true)
      }
      setError(false)
      try {
        applyResult(await requestOAuthState())
      } catch {
        setError(true)
      } finally {
        setLoading(false)
        setRefreshing(false)
      }
    },
    [applyResult],
  )

  useEffect(() => {
    if (!active) return
    let cancelled = false
    requestOAuthState()
      .then((result) => {
        if (!cancelled) applyResult(result)
      })
      .catch(() => {
        if (!cancelled) setError(true)
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [active, applyResult])

  async function applyScopeUpdate(grant: MCPOAuthGrant, allowWrite: boolean, reauthTicket?: string) {
    setUpdatingId(grant.id)
    try {
      const updated = await api.put<MCPOAuthGrant>(
        `/mcp/oauth/grants/${grant.id}`,
        { allow_write: allowWrite },
        {
          headers: reauthTicket ? { "X-Reauth-Ticket": reauthTicket } : undefined,
          errorHandling: "toast",
        },
      )
      setGrants((prev) => prev.map((item) => (item.id === updated.id ? updated : item)))
      toast.success(
        allowWrite
          ? t("settings.mcpOAuth.scopeUpdatedWrite")
          : t("settings.mcpOAuth.scopeUpdatedReadOnly"),
      )
    } catch {
      // API helper displays the error toast.
    } finally {
      setUpdatingId(null)
    }
  }

  function handleScopeChange(grant: MCPOAuthGrant, nextValue: string) {
    const nextAllowWrite = nextValue === "read_write"
    const currentWrite = grantHasWrite(grant)
    if (nextAllowWrite === currentWrite || updatingId !== null) return

    if (nextAllowWrite) {
      setEscalateTarget(grant)
      return
    }
    void applyScopeUpdate(grant, false)
  }

  async function confirmRevoke() {
    if (!revokeTarget || revoking) return
    const target = revokeTarget
    setRevoking(true)
    try {
      await api.delete(`/mcp/oauth/grants/${target.id}`, { errorHandling: "toast" })
      setGrants((prev) => prev.filter((grant) => grant.id !== target.id))
      setRevokeTarget(null)
      toast.success(t("settings.mcpOAuth.revokeSuccess"))
    } catch {
      // API helper displays the error toast.
    } finally {
      setRevoking(false)
    }
  }

  const isReady = Boolean(info?.enabled && info.configured)

  return (
    <section className="space-y-4">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-base font-semibold tracking-tight select-none">
              {t("settings.mcpOAuth.title")}
            </h2>
            {!loading && !error && (
              <Badge variant="secondary" className="text-xs">
                {grants.length}
              </Badge>
            )}
            {!loading && !error && info && (
              isReady ? (
                <Badge
                  variant="outline"
                  className="border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 text-xs"
                >
                  <CheckCircle2 className="size-3" />
                  {t("settings.mcpOAuth.statusReady")}
                </Badge>
              ) : (
                <Badge
                  variant="outline"
                  className="border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400 text-xs"
                >
                  <AlertCircle className="size-3" />
                  {info.enabled
                    ? t("settings.mcpOAuth.statusNeedsSiteUrl")
                    : t("settings.mcpOAuth.statusDisabled")}
                </Badge>
              )
            )}
          </div>
          <p className="mt-0.5 text-sm text-muted-foreground">
            {t("settings.mcpOAuth.description")}
          </p>
        </div>

        <Tooltip content={t("settings.mcpOAuth.refresh")}>
          <Button
            size="icon-sm"
            variant="ghost"
            disabled={loading || refreshing}
            onClick={() => void load(true)}
            aria-label={t("settings.mcpOAuth.refresh")}
          >
            <RefreshCw className={`size-4 ${refreshing ? "animate-spin" : ""}`} />
          </Button>
        </Tooltip>
      </div>

      {loading ? (
        <div className="space-y-3">
          <div className="rounded-md border bg-card p-3 skeleton-shimmer space-y-2">
            <Skeleton className="h-3.5 w-28" />
            <Skeleton className="h-8 w-full" />
          </div>
          <div className="space-y-2">
            {Array.from({ length: 2 }).map((_, i) => (
              <div
                key={i}
                className="flex items-center justify-between gap-3 rounded-md border bg-card px-3 py-3 skeleton-shimmer subscription-card-enter"
                style={{ "--card-delay": `${i * 45}ms` } as React.CSSProperties}
              >
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="flex items-center gap-2">
                    <Skeleton className="h-4 w-36" />
                    <Skeleton className="h-5 w-16 rounded-full" />
                  </div>
                  <Skeleton className="h-3 w-48" />
                  <Skeleton className="h-3 w-64" />
                </div>
                <div className="flex items-center gap-2">
                  <Skeleton className="h-8 w-28 rounded-md" />
                  <Skeleton className="size-8 rounded-md" />
                </div>
              </div>
            ))}
          </div>
        </div>
      ) : error ? (
        <div role="alert" className="flex items-center justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2.5">
          <p className="text-sm text-destructive">{t("settings.mcpOAuth.loadFailed")}</p>
          <Button size="sm" variant="outline" onClick={() => void load()}>
            {t("settings.mcpOAuth.retry")}
          </Button>
        </div>
      ) : (
        <div className="space-y-4">
          {isReady && info ? (
            <div className="space-y-2 rounded-md border bg-muted/40 p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-muted-foreground">
                  {t("settings.mcpOAuth.endpointLabel")}
                </span>
                <span className="text-[11px] text-muted-foreground">
                  {t("settings.mcpOAuth.protocolHint")}
                </span>
              </div>
              <div className="flex items-center gap-2 rounded-md border bg-background px-2.5 py-1.5">
                <code className="min-w-0 flex-1 break-all text-xs">{info.url}</code>
                <CopyButton
                  text={info.url}
                  variant="ghost"
                  size="icon-sm"
                  label={t("common.copy")}
                  copiedLabel={t("common.copied")}
                  successToast={t("settings.mcpOAuth.endpointCopied")}
                />
              </div>
            </div>
          ) : (
            <div className="flex items-start gap-2.5 rounded-md border border-dashed bg-muted/30 px-3 py-2.5 text-sm text-muted-foreground">
              <AlertCircle className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
              <p>
                {info?.enabled
                  ? t("settings.mcpOAuth.configureSiteUrlHint")
                  : t("settings.mcpOAuth.configureHint")}
              </p>
            </div>
          )}

          {grants.length === 0 ? (
            <div className="rounded-md border border-dashed py-7 text-center">
              <Link2 className="mx-auto size-7 text-muted-foreground/50" />
              <p className="mt-2 text-sm font-medium text-muted-foreground">
                {t("settings.mcpOAuth.empty")}
              </p>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("settings.mcpOAuth.emptyDescription")}
              </p>
            </div>
          ) : (
            <div className="space-y-2">
              {grants.map((grant) => {
                const hasWrite = grantHasWrite(grant)
                const isUpdating = updatingId === grant.id
                return (
                  <div
                    key={grant.id}
                    className="flex flex-col gap-3 rounded-md border bg-card px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 flex-1 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <p className="text-sm font-medium break-words">{grant.client_name}</p>
                        {hasWrite ? (
                          <Badge
                            variant="outline"
                            className="border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400 text-[11px]"
                          >
                            <Pencil className="size-3" />
                            {t("settings.apiKeys.scopeReadWrite")}
                          </Badge>
                        ) : (
                          <Badge variant="secondary" className="text-[11px]">
                            <Eye className="size-3" />
                            {t("settings.apiKeys.scopeReadOnly")}
                          </Badge>
                        )}
                      </div>

                      <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <span className="shrink-0">{t("settings.mcpOAuth.clientId")}:</span>
                        <code
                          title={grant.client_id}
                          className="min-w-0 truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]"
                        >
                          {grant.client_id}
                        </code>
                        <CopyButton
                          text={grant.client_id}
                          variant="ghost"
                          size="icon-sm"
                          className="size-6 shrink-0"
                          label={t("common.copy")}
                          copiedLabel={t("common.copied")}
                        />
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                        {grant.created_at && (
                          <span className="inline-flex items-center gap-1">
                            <ShieldCheck className="size-3 shrink-0" />
                            {t("settings.mcpOAuth.authorizedAt", {
                              date: formatDateTime(grant.created_at),
                            })}
                          </span>
                        )}
                        <span className="inline-flex items-center gap-1">
                          <Clock className="size-3 shrink-0" />
                          {t("settings.mcpOAuth.lastUsed", {
                            date: formatDateTime(grant.last_used_at),
                          })}
                        </span>
                        <span>
                          {t("settings.mcpOAuth.expires", {
                            date: formatDateTime(grant.expires_at),
                          })}
                        </span>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center justify-end gap-2">
                      <Select
                        value={hasWrite ? "read_write" : "read"}
                        disabled={isUpdating || revoking}
                        onValueChange={(value) => handleScopeChange(grant, value)}
                      >
                        <SelectTrigger
                          size="sm"
                          className="w-[132px]"
                          aria-label={t("settings.mcpOAuth.permissionModeLabel")}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="read">
                            {t("settings.apiKeys.scopeReadOnly")}
                          </SelectItem>
                          <SelectItem value="read_write">
                            {t("settings.apiKeys.scopeReadWrite")}
                          </SelectItem>
                        </SelectContent>
                      </Select>

                      <Tooltip content={t("settings.mcpOAuth.revoke")}>
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          className="text-destructive hover:text-destructive"
                          disabled={isUpdating || revoking}
                          onClick={() => setRevokeTarget(grant)}
                          aria-label={t("settings.mcpOAuth.revoke")}
                        >
                          <Unplug className="size-4" />
                        </Button>
                      </Tooltip>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </div>
      )}

      <ReauthDialog
        operation="update_mcp_oauth_grant"
        open={escalateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setEscalateTarget(null)
        }}
        onVerified={async (ticket) => {
          if (!escalateTarget) return
          const target = escalateTarget
          setEscalateTarget(null)
          await applyScopeUpdate(target, true, ticket)
        }}
        title={t("settings.mcpOAuth.updateScopeReauth.title")}
        description={t("settings.mcpOAuth.updateScopeReauth.description", {
          client: escalateTarget?.client_name ?? "",
        })}
      />

      <Dialog
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open && !revoking) setRevokeTarget(null)
        }}
      >
        <DialogContent className="w-[calc(100vw-2rem)] max-w-md">
          <DialogHeader>
            <DialogTitle>{t("settings.mcpOAuth.revokeDialogTitle")}</DialogTitle>
            <DialogDescription>
              {t("settings.mcpOAuth.revokeDialogDescription", {
                client: revokeTarget?.client_name ?? "",
              })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="outline"
              disabled={revoking}
              onClick={() => setRevokeTarget(null)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={revoking}
              onClick={() => void confirmRevoke()}
            >
              {revoking ? t("common.loading") : t("settings.mcpOAuth.revoke")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  )
}
