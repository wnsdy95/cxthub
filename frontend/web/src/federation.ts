interface OIDCConnection {
 enterprise_id: string; domain: string; issuer: string; client_id: string;
 auth_method: 'client_secret_basic' | 'client_secret_post'; revision: string;
}
export interface OIDCView {
 available: boolean; configured: boolean; connection?: OIDCConnection;
 callback_uri: string; linked: boolean; verified_until?: string;
}
export interface OIDCInput {
 domain: string; issuer: string; client_id: string; client_secret: string;
 auth_method: OIDCConnection['auth_method']; revision: string;
}
interface SAMLSigningRotation { id: string; state: 'prepared' | 'active'; certificate: string; created_at: string; activated_at?: string; verified_at?: string }
interface SAMLCertificateInfo { fingerprint: string; not_before: string; not_after: string; status: 'valid' | 'expiring' | 'expired' | 'not_yet_valid' }
export interface SAMLSigningInput { revision: string; action: 'prepare' | 'activate' | 'cancel' | 'rollback' | 'retire'; trust_confirmed: boolean }
export interface SAMLConnection { enterprise_id: string; domain: string; issuer: string; revision: string; certificate: string; rotation?: SAMLSigningRotation }
export interface SAMLView { available: boolean; configured: boolean; connection?: SAMLConnection; entity_id: string; acs: string; linked: boolean; verified_until?: string; signing_certificate?: SAMLCertificateInfo; alternate_certificate?: SAMLCertificateInfo }
export interface SAMLInput { domain: string; metadata: string; revision: string }
export interface AssurancePolicy { enterprise_id: string; revision: string; max_age_hours: number }
export interface CredentialApprovalInput { protocol: 'oidc' | 'saml'; connection_revision: string; policy_revision: string }
interface CredentialAssurance {
 id: string; kind: 'cli' | 'mcp'; label: string; hint?: string; created_at: string; expires_at: string;
 state: 'unapproved' | 'approved' | 'expired' | 'revoked' | 'verification_changed';
 protocol?: 'oidc' | 'saml'; authenticated_at?: string; verified_until?: string;
}
export interface CredentialAssurancesView {
 available: boolean; policy?: AssurancePolicy; browser_proof?: CredentialApprovalInput;
 approval_available_until?: string; credentials: CredentialAssurance[];
}
export interface CredentialAssessment {
 state: 'unverified' | 'verified' | 'expired' | 'revoked' | 'verification_changed';
 protocol?: 'oidc' | 'saml'; authenticated_at?: string; verified_until?: string;
}
export interface OwnerRecoveryView {
 available: boolean; revision: string; state: 'unprepared' | 'ready' | 'consumed' | 'revoked';
 ready: boolean; pending_until?: string; repair_until?: string;
}
export interface PreparedOwnerRecovery { revision: string; code: string; pending_until: string }
export interface EnterpriseAccessPolicy {
 enterprise_id: string; revision: string; require_sso: boolean; require_mfa: boolean;
 accepted_amr: string[]; accepted_acr: string[]; updated_by?: string; updated_at?: string;
}
export interface EnterpriseAccessPolicyInput {
 revision: string; require_sso: boolean; require_mfa: boolean; accepted_amr: string[]; accepted_acr: string[];
}
export interface EnterpriseAccessPolicyView {
 available: boolean; policy: EnterpriseAccessPolicy; credential: CredentialAssessment; credential_mfa: boolean;
 evidence_amr?: string[]; evidence_acr?: string; recovery_ready: boolean; recoverable_owners: number; repair_until?: string;
}
