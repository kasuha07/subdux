import { useEffect, useState } from "react"
import { Link, useSearchParams } from "react-router"
import { useTranslation } from "react-i18next"
import { Eye, ExternalLink, Pencil, ShieldCheck, User } from "lucide-react"
import ReauthDialog from "@/features/admin/reauth-dialog"
import { api, getUser, isBackendAPIError } from "@/lib/api"
import { cn } from "@/lib/utils"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Separator } from "@/components/ui/separator"

interface ConsentInfo {
  client_id: string
  client_name: string
  redirect_uri: string
  scopes: string[]
}

export default function MCPConsentPage() {
  const [params] = useSearchParams()
  const request = params.get("request") ?? ""
  // A new interaction must start with fresh client details and read-only
  // permission, including when the router changes the URL without a reload.
  return <MCPConsentRequest key={request} request={request} />
}

function MCPConsentRequest({ request }: { request: string }) {
  const { t } = useTranslation()
  const [info, setInfo] = useState<ConsentInfo | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [allowWrite, setAllowWrite] = useState(false)
  const [reauthOpen, setReauthOpen] = useState(false)

  useEffect(() => {
    let cancelled = false
    if (!/^[A-Za-z0-9_-]{43}$/.test(request)) {
      return
    }
    api.get<ConsentInfo>(`/mcp/oauth/requests/${request}`)
      .then((result) => { if (!cancelled) setInfo(result) })
      .catch(() => { if (!cancelled) setError(t("settings.mcpOAuth.invalidRequest")) })
    return () => { cancelled = true }
  }, [request, t])

  async function decide(approve: boolean, reauthTicket?: string) {
    if (busy || !info) return
    setBusy(true)
    setError("")
    try {
      const result = await api.post<{ redirect_uri: string }>(
        `/mcp/oauth/requests/${request}`,
        { approve, allow_write: allowWrite },
        reauthTicket ? { headers: { "X-Reauth-Ticket": reauthTicket } } : undefined,
      )
      // The backend binds this URI to validated client metadata and the
      // displayed interaction. Tokens are exchanged by the client, not here.
      window.location.replace(result.redirect_uri)
    } catch (err) {
      // A rejected step-up ticket leaves the interaction undecided, so show
      // that reason instead of claiming the request itself is unusable.
      const reauthFailed = approve && isBackendAPIError(err) && err.status === 400 && err.code !== "mcp_oauth_request_invalid"
      setError(reauthFailed ? err.message : t("settings.mcpOAuth.invalidRequest"))
      setBusy(false)
    }
  }

  const invalid = !/^[A-Za-z0-9_-]{43}$/.test(request)
  const clientRequestedWrite = info?.scopes.includes("write") ?? false

  return (
    <div className="flex min-h-screen items-center justify-center px-4 py-8">
      <Card className="w-full max-w-md">
        <CardHeader className="space-y-1.5">
          <div className="flex items-center gap-2">
            <ShieldCheck className="size-5 text-primary" />
            <CardTitle>{t("settings.mcpOAuth.consentTitle")}</CardTitle>
          </div>
          <CardDescription>{t("settings.mcpOAuth.consentDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {(error || invalid) && (
            <div role="alert" className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {error || t("settings.mcpOAuth.invalidRequest")}
            </div>
          )}
          {!info && !error && !invalid && (
            <p role="status" className="text-sm text-muted-foreground">{t("common.loading")}</p>
          )}
          {info && (
            <>
              <div className="space-y-2 rounded-md border bg-muted/40 p-3 text-sm">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="font-medium break-words">{info.client_name}</p>
                    <p className="mt-0.5 break-all font-mono text-xs text-muted-foreground">{info.client_id}</p>
                  </div>
                </div>
                <Separator />
                <div className="space-y-1 text-xs text-muted-foreground">
                  <p className="flex items-center gap-1.5">
                    <User className="size-3.5 shrink-0" />
                    <span>{t("settings.mcpOAuth.signedInAs", { name: getUser()?.username ?? "" })}</span>
                  </p>
                  <p className="flex items-start gap-1.5 break-all">
                    <ExternalLink className="mt-0.5 size-3.5 shrink-0" />
                    <span>{t("settings.mcpOAuth.redirectTo", { uri: info.redirect_uri })}</span>
                  </p>
                </div>
              </div>

              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <p id="mcp-permission-label" className="text-sm font-medium">
                    {t("settings.mcpOAuth.permissionModeLabel")}
                  </p>
                  {clientRequestedWrite && (
                    <Badge variant="outline" className="text-[11px]">
                      {t("settings.mcpOAuth.clientRequestedWrite")}
                    </Badge>
                  )}
                </div>
                <div
                  role="radiogroup"
                  aria-labelledby="mcp-permission-label"
                  className="grid gap-2"
                >
                  <button
                    id="mcp-permission-read"
                    type="button"
                    role="radio"
                    aria-checked={!allowWrite}
                    disabled={busy}
                    onClick={() => setAllowWrite(false)}
                    className={cn(
                      "flex items-start gap-3 rounded-md border p-3 text-left transition-colors",
                      !allowWrite
                        ? "border-primary bg-primary/5 ring-1 ring-primary/20"
                        : "border-border hover:bg-muted/50",
                      busy && "pointer-events-none opacity-60",
                    )}
                  >
                    <Eye className={cn("mt-0.5 size-4 shrink-0", !allowWrite ? "text-primary" : "text-muted-foreground")} />
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span className="text-sm font-medium">{t("settings.apiKeys.scopeReadOnly")}</span>
                        <Badge variant="secondary" className="text-[10px] px-1.5 py-0">
                          {t("settings.mcpOAuth.recommended")}
                        </Badge>
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {t("settings.mcpOAuth.readPermission")}
                      </p>
                    </div>
                  </button>

                  <button
                    id="mcp-permission-write"
                    type="button"
                    role="radio"
                    aria-checked={allowWrite}
                    disabled={busy}
                    onClick={() => setAllowWrite(true)}
                    className={cn(
                      "flex items-start gap-3 rounded-md border p-3 text-left transition-colors",
                      allowWrite
                        ? "border-primary bg-primary/5 ring-1 ring-primary/20"
                        : "border-border hover:bg-muted/50",
                      busy && "pointer-events-none opacity-60",
                    )}
                  >
                    <Pencil className={cn("mt-0.5 size-4 shrink-0", allowWrite ? "text-primary" : "text-muted-foreground")} />
                    <div className="min-w-0 space-y-0.5">
                      <span className="text-sm font-medium">{t("settings.apiKeys.scopeReadWrite")}</span>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {t("settings.mcpOAuth.writePermission")}
                      </p>
                    </div>
                  </button>
                </div>
              </div>

              <p className="text-xs leading-relaxed text-muted-foreground">
                {t("settings.mcpOAuth.accessDescription")}
              </p>

              <div className="flex gap-2">
                <Button className="flex-1" disabled={busy} onClick={() => setReauthOpen(true)}>
                  {busy ? t("common.loading") : t("settings.mcpOAuth.authorize")}
                </Button>
                <Button variant="outline" disabled={busy} onClick={() => void decide(false)}>
                  {t("settings.mcpOAuth.deny")}
                </Button>
              </div>
            </>
          )}
          <Button variant="ghost" size="sm" className="w-full" asChild>
            <Link to="/">{t("settings.mcpOAuth.back")}</Link>
          </Button>
        </CardContent>
      </Card>
      {/* Approval mints a refreshable machine credential, so it needs the
          same step-up as creating an API key. Denying never does. */}
      <ReauthDialog
        operation="authorize_mcp_client"
        open={reauthOpen}
        onOpenChange={setReauthOpen}
        onVerified={(ticket) => decide(true, ticket)}
        title={t("settings.mcpOAuth.reauth.title")}
        description={t("settings.mcpOAuth.reauth.description")}
      />
    </div>
  )
}
