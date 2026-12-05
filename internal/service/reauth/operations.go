package reauth

// Operation identifiers scope a ticket to a single sensitive action so a ticket
// minted for one operation cannot authorize another.
const (
	ReauthOperationBackup                  = "backup"
	ReauthOperationBackupRun               = "backup_run"
	ReauthOperationBackupDestinationCreate = "backup_destination_create"
	ReauthOperationBackupDestinationUpdate = "backup_destination_update"
	ReauthOperationBackupDestinationDelete = "backup_destination_delete"
	// ReauthOperationBackupDestinationTest covers probing an unsaved backup
	// destination: the request names an arbitrary host or absolute directory.
	ReauthOperationBackupDestinationTest = "backup_destination_test"
	ReauthOperationRestore               = "restore"
	ReauthOperationChangeEmail           = "change_email"
	ReauthOperationAddPasskey            = "add_passkey"
	ReauthOperationDeletePasskey         = "delete_passkey"
	ReauthOperationEnableTOTP            = "enable_totp"
	ReauthOperationDisableTOTP           = "disable_totp"
	ReauthOperationConnectOIDC           = "connect_oidc"
	ReauthOperationDeleteOIDCConnection  = "delete_oidc_connection"
	ReauthOperationCreateAPIKey          = "create_api_key"
	ReauthOperationDeleteAPIKey          = "delete_api_key"
	ReauthOperationCreateAdminUser       = "create_admin_user"
	ReauthOperationChangeUserRole        = "change_user_role"
	ReauthOperationChangeUserStatus      = "change_user_status"
	ReauthOperationAdminDisableTOTP      = "admin_disable_user_totp"
	ReauthOperationAdminDisablePasskeys  = "admin_disable_user_passkeys"
	ReauthOperationDeleteUser            = "delete_user"
	ReauthOperationExportRedacted        = "export_redacted"
	ReauthOperationExportSecrets         = "export_secrets"
	ReauthOperationImportSubdux          = "import_subdux"
	ReauthOperationImportWallos          = "import_wallos"
	ReauthOperationAuthorizeMCPClient    = "authorize_mcp_client"
	ReauthOperationUpdateMCPGrant        = "update_mcp_oauth_grant"
	// ReauthOperationAdminSecuritySettings covers admin settings that decide
	// which identity provider is trusted and how outbound requests are
	// filtered. See admin.Service.SettingsUpdateRequiresReauth.
	ReauthOperationAdminSecuritySettings = "admin_security_settings"
)

// IsValidReauthOperation reports whether operation is a known reauth operation.
// It is the single source of truth for the set of valid operations.
func IsValidReauthOperation(operation string) bool {
	switch operation {
	case ReauthOperationBackup,
		ReauthOperationBackupRun,
		ReauthOperationBackupDestinationCreate,
		ReauthOperationBackupDestinationUpdate,
		ReauthOperationBackupDestinationDelete,
		ReauthOperationBackupDestinationTest,
		ReauthOperationRestore,
		ReauthOperationChangeEmail,
		ReauthOperationAddPasskey,
		ReauthOperationDeletePasskey,
		ReauthOperationEnableTOTP,
		ReauthOperationDisableTOTP,
		ReauthOperationConnectOIDC,
		ReauthOperationDeleteOIDCConnection,
		ReauthOperationCreateAPIKey,
		ReauthOperationDeleteAPIKey,
		ReauthOperationCreateAdminUser,
		ReauthOperationChangeUserRole,
		ReauthOperationChangeUserStatus,
		ReauthOperationAdminDisableTOTP,
		ReauthOperationAdminDisablePasskeys,
		ReauthOperationDeleteUser,
		ReauthOperationExportRedacted,
		ReauthOperationExportSecrets,
		ReauthOperationImportSubdux,
		ReauthOperationImportWallos,
		ReauthOperationAuthorizeMCPClient,
		ReauthOperationUpdateMCPGrant,
		ReauthOperationAdminSecuritySettings:
		return true
	default:
		return false
	}
}

// OperationForCreateUserRole returns the step-up operation needed by the
// current admin-user creation policy. Creating a regular user remains unchanged
// and does not require a reauth ticket.
func OperationForCreateUserRole(role string) (string, bool) {
	if role == "admin" {
		return ReauthOperationCreateAdminUser, true
	}
	return "", false
}

func OperationForExport(includeSecrets bool) string {
	if includeSecrets {
		return ReauthOperationExportSecrets
	}
	return ReauthOperationExportRedacted
}
