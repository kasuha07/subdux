import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Fingerprint, KeyRound } from "lucide-react";
import { Link } from "react-router";
import { toast } from "@/lib/toast";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, isBackendAPIError } from "@/lib/api";
import {
  getPasskeyCredential,
  isPasskeySupported,
  type CredentialAssertionJSON,
} from "@/lib/passkey";
import { getPasskeyErrorMessage } from "@/lib/passkey-error";
import type {
  OIDCConfig,
  OIDCStartResponse,
  PasskeyBeginResult,
  ReauthMethods,
} from "@/types";

type ReauthOperation =
  | "backup"
  | "backup_run"
  | "backup_schedule"
  | "restore"
  | "change_email"
  | "add_passkey"
  | "delete_passkey"
  | "enable_totp"
  | "disable_totp"
  | "connect_oidc"
  | "delete_oidc_connection"
  | "create_api_key"
  | "delete_api_key"
  | "create_admin_user"
  | "change_user_role"
  | "change_user_status"
  | "admin_disable_user_totp"
  | "admin_disable_user_passkeys"
  | "delete_user"
  | "export_redacted"
  | "export_secrets"
  | "import_subdux"
  | "import_wallos"
  | "authorize_mcp_client"
  | "update_mcp_oauth_grant"
  | "backup_destination_create"
  | "backup_destination_update"
  | "backup_destination_delete"
  | "backup_destination_test"
  | "admin_security_settings";

export interface ReauthScope {
  destination_id: number;
  destination_revision: number;
}

// Base path for the step-up re-authentication API. The endpoints live in a
// shared (human-session, not admin-only) group, so this dialog is not coupled
// to the admin surface and can be reused for other sensitive operations.
const REAUTH_API_BASE = "/reauth";

interface ReauthDialogProps {
  operation: ReauthOperation;
  scope?: ReauthScope;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // Called once a factor is verified, receiving the single-use ticket to pass
  // to the sensitive endpoint. The dialog closes itself after invoking this.
  onVerified: (ticket: string) => void | Promise<void>;
  title: string;
  description: string;
  confirmVariant?: "default" | "destructive";
  layer?: "base" | "stacked";
}

export default function ReauthDialog({
  operation,
  scope,
  open,
  onOpenChange,
  onVerified,
  title,
  description,
  confirmVariant = "default",
  layer = "base",
}: ReauthDialogProps) {
  const { t } = useTranslation();
  const [methods, setMethods] = useState<ReauthMethods>({
    password: true,
    password_requires_totp: false,
    passkey: false,
    oidc: false,
  });
  const [oidcConfig, setOidcConfig] = useState<OIDCConfig | null>(null);
  const [password, setPassword] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [busy, setBusy] = useState(false);
  // Tracks a live OIDC popup so we don't open a second one and can react to the
  // user closing it manually.
  const oidcPopupRef = useRef<Window | null>(null);

  // Reset transient state each time the dialog transitions to open. This runs
  // during render (React's documented pattern) rather than in an effect so we
  // don't need a remounting `key` on the parent — remounting churns Radix's
  // dismissable layer, which races its module-global body `pointer-events`
  // bookkeeping and can leave the page stuck behind an invisible mask.
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setMethods({
        password: true,
        password_requires_totp: false,
        passkey: false,
        oidc: false,
      });
      setPassword("");
      setTotpCode("");
      setBusy(false);
    }
  }

  const passkeySupported = isPasskeySupported();

  function withScope(payload: Record<string, unknown>): Record<string, unknown> {
    return scope ? { ...payload, ...scope } : payload;
  }

  const scopeDestinationId = scope?.destination_id;
  const scopeDestinationRevision = scope?.destination_revision;

  useEffect(() => {
    if (!open) {
      return;
    }
    // Discover which factors this user can present.
    let cancelled = false;
    const methodParams = new URLSearchParams({ operation });
    if (scopeDestinationId !== undefined && scopeDestinationRevision !== undefined) {
      methodParams.set("destination_id", String(scopeDestinationId));
      methodParams.set("destination_revision", String(scopeDestinationRevision));
    }
    api
      .get<ReauthMethods>(`${REAUTH_API_BASE}/methods?${methodParams.toString()}`)
      .then((result) => {
        if (!cancelled && result) {
          setMethods(result);
        }
      })
      .catch(() => {
        // Password is always a valid attempt; fall back to it if discovery fails.
        if (!cancelled) {
          setMethods({
            password: true,
            password_requires_totp: false,
            passkey: false,
            oidc: false,
          });
        }
      });
    // The provider name is only needed to label the OIDC button; failure is
    // non-fatal (the button falls back to a generic label).
    api
      .get<OIDCConfig>("/auth/oidc/config")
      .then((config) => {
        if (!cancelled && config) {
          setOidcConfig(config);
        }
      })
      .catch(() => void 0);
    return () => {
      cancelled = true;
    };
  }, [open, operation, scopeDestinationId, scopeDestinationRevision]);

  // If the dialog unmounts (parent closes it) while an OIDC popup is still open,
  // close the orphaned popup so it can't post back to a gone listener.
  useEffect(() => {
    return () => {
      oidcPopupRef.current?.close();
      oidcPopupRef.current = null;
    };
  }, []);

  async function verified(ticket: string) {
    onOpenChange(false);
    await onVerified(ticket);
  }

  async function handlePasswordConfirm() {
    if (
      busy ||
      password.trim() === "" ||
      (methods.password_requires_totp && totpCode.trim() === "")
    ) {
      return;
    }
    setBusy(true);
    try {
      const { ticket } = await api.post<{ ticket: string }>(
        `${REAUTH_API_BASE}/password`,
        withScope({
          operation,
          password,
          code: totpCode.trim(),
        }),
        { errorHandling: "toast" },
      );
      await verified(ticket);
    } catch {
      // api.post surfaces the backend message via toast; keep the dialog open
      // so the admin can correct the password.
      setBusy(false);
    }
  }

  async function handlePasskeyConfirm() {
    if (busy) {
      return;
    }
    if (!passkeySupported) {
      toast.error(t("admin.backup.reauth.passkeyUnsupported"));
      return;
    }
    setBusy(true);
    try {
      const begin = await api.post<PasskeyBeginResult<CredentialAssertionJSON>>(
        `${REAUTH_API_BASE}/passkey/start`,
        withScope({ operation }),
        { errorHandling: "toast" },
      );
      const credential = await getPasskeyCredential(begin.options);
      const { ticket } = await api.post<{ ticket: string }>(
        `${REAUTH_API_BASE}/passkey/finish`,
        withScope({
          operation,
          session_id: begin.session_id,
          credential,
        }),
        { errorHandling: "toast" },
      );
      await verified(ticket);
    } catch (err) {
      // Backend failures already toast via api.post. Surface browser/WebAuthn
      // errors (user cancelled, no authenticator, etc.); suppress duplicate
      // toasts when the API layer already surfaced a BackendAPIError.
      if (err instanceof DOMException) {
        toast.error(
          getPasskeyErrorMessage(err, t, "admin.backup.reauth.passkeyError"),
        );
      } else if (!isBackendAPIError(err)) {
        toast.error(t("admin.backup.reauth.passkeyError"));
      }
      setBusy(false);
    }
  }

  async function handleOIDCConfirm() {
    if (busy) {
      return;
    }

    // Open the popup synchronously inside the click handler; browsers block
    // window.open() issued from an async continuation. It briefly shows about:blank
    // while the authorization URL is fetched.
    const popup = window.open("", "oidc-reauth", "width=520,height=640");
    if (!popup) {
      toast.error(t("admin.backup.reauth.oidcPopupBlocked"));
      return;
    }
    const popupWin: Window = popup;
    oidcPopupRef.current = popupWin;
    setBusy(true);

    try {
      const { authorization_url } = await api.post<OIDCStartResponse>(
        `${REAUTH_API_BASE}/oidc/start`,
        withScope({ operation }),
        { errorHandling: "toast" },
      );
      popupWin.location.href = authorization_url;

      // Wait for the callback popup (same origin, on /oidc/reauth) to post its
      // outcome back, or for the user to close the popup without finishing.
      await new Promise<void>((resolve, reject) => {
        function cleanup() {
          window.removeEventListener("message", onMessage);
          window.clearInterval(pollClosed);
          oidcPopupRef.current = null;
        }
        function onMessage(event: MessageEvent) {
          if (event.origin !== window.location.origin) {
            return;
          }
          if (event.data?.type !== "oidc-reauth") {
            return;
          }
          cleanup();
          popupWin.close();
          resolve();
        }
        const pollClosed = window.setInterval(() => {
          if (popupWin.closed) {
            cleanup();
            reject(new DOMException("popup closed", "AbortError"));
          }
        }, 500);
        window.addEventListener("message", onMessage);
      });

      const { ticket } = await api.post<{ ticket: string }>(
        `${REAUTH_API_BASE}/oidc/finish`,
        withScope({ operation }),
        { errorHandling: "toast" },
      );
      await verified(ticket);
    } catch (err) {
      // Backend failures already toast via api.post. A user-closed popup throws
      // an AbortError with no toast, so surface a generic message only for that.
      if (err instanceof DOMException) {
        toast.error(t("admin.backup.reauth.oidcCancelled"));
      }
      oidcPopupRef.current?.close();
      oidcPopupRef.current = null;
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          onOpenChange(false);
        }
      }}
    >
      <DialogContent layer={layer} className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>

        {methods.password && (
          <div className="space-y-2">
            <Label htmlFor="reauth-password">
              {t("admin.backup.reauth.passwordLabel")}
            </Label>
            <Input
              id="reauth-password"
              type="password"
              autoComplete="current-password"
              autoFocus
              value={password}
              disabled={busy}
              onChange={(event) => setPassword(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  void handlePasswordConfirm();
                }
              }}
            />
          </div>
        )}

        {methods.password && methods.password_requires_totp && (
          <div className="space-y-2">
            <Label htmlFor="reauth-totp-code">
              {t("admin.backup.reauth.totpCodeLabel")}
            </Label>
            <p className="text-sm text-muted-foreground">
              {t("admin.backup.reauth.totpCodeDescription")}
            </p>
            <Input
              id="reauth-totp-code"
              inputMode="numeric"
              autoComplete="one-time-code"
              placeholder={t("auth.login.twoFactor.codePlaceholder")}
              value={totpCode}
              disabled={busy}
              onChange={(event) => setTotpCode(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  void handlePasswordConfirm();
                }
              }}
            />
          </div>
        )}

        {!methods.password && (
          <p className="text-sm text-muted-foreground">
            {t("admin.backup.reauth.passwordDisabled")}
          </p>
        )}

        {methods.passkey && passkeySupported && (
          <div className="space-y-2">
            {methods.password && (
              <div className="relative">
                <div className="absolute inset-0 flex items-center">
                  <span className="w-full border-t" />
                </div>
                <div className="relative flex justify-center text-xs uppercase">
                  <span className="bg-background px-2 text-muted-foreground">
                    {t("admin.backup.reauth.or")}
                  </span>
                </div>
              </div>
            )}
            <Button
              type="button"
              variant="outline"
              className="w-full"
              disabled={busy}
              onClick={() => void handlePasskeyConfirm()}
            >
              <Fingerprint className="size-4" />
              {t("admin.backup.reauth.usePasskey")}
            </Button>
          </div>
        )}

        {methods.oidc && (
          <div className="space-y-2">
            {(methods.password || (methods.passkey && passkeySupported)) && (
              <div className="relative">
                <div className="absolute inset-0 flex items-center">
                  <span className="w-full border-t" />
                </div>
                <div className="relative flex justify-center text-xs uppercase">
                  <span className="bg-background px-2 text-muted-foreground">
                    {t("admin.backup.reauth.or")}
                  </span>
                </div>
              </div>
            )}
            <Button
              type="button"
              variant="outline"
              className="w-full"
              disabled={busy}
              onClick={() => void handleOIDCConfirm()}
            >
              <KeyRound className="size-4" />
              {oidcConfig?.provider_name
                ? t("admin.backup.reauth.useOIDCNamed", {
                    provider: oidcConfig.provider_name,
                  })
                : t("admin.backup.reauth.useOIDC")}
            </Button>
            {!methods.passkey && (
              <p className="text-xs text-muted-foreground">
                {t("admin.backup.reauth.passkeyHint")}{" "}
                <Link
                  to="/settings"
                  className="underline underline-offset-4 hover:text-foreground"
                >
                  {t("admin.backup.reauth.passkeyHintLink")}
                </Link>
              </p>
            )}
          </div>
        )}

        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={busy}
          >
            {t("admin.backup.cancel")}
          </Button>
          {methods.password && (
            <Button
              variant={confirmVariant}
              onClick={() => void handlePasswordConfirm()}
              disabled={
                busy ||
                password.trim() === "" ||
                (methods.password_requires_totp && totpCode.trim() === "")
              }
            >
              {t("admin.backup.reauth.confirm")}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
