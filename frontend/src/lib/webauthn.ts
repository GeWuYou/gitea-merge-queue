export type WebAuthnJSON = Record<string, unknown>

export function isPasskeySupported(): boolean {
  if (typeof window === 'undefined' || typeof navigator === 'undefined') {
    return false
  }
  return (
    Boolean(window.isSecureContext) &&
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator.credentials?.create === 'function' &&
    typeof navigator.credentials?.get === 'function'
  )
}

export function suggestPasskeyName(): string {
  if (typeof navigator === 'undefined') {
    return 'Passkey'
  }
  const ua = navigator.userAgent || ''
  let browser = 'Browser'
  if (ua.includes('Edg/')) browser = 'Edge'
  else if (ua.includes('Firefox/')) browser = 'Firefox'
  else if (ua.includes('Chrome/') && !ua.includes('Edg/')) browser = 'Chrome'
  else if (ua.includes('Safari/') && !ua.includes('Chrome/')) browser = 'Safari'

  let os = ''
  if (ua.includes('Windows')) os = 'Windows'
  else if (ua.includes('Mac OS X') || ua.includes('Macintosh')) os = 'macOS'
  else if (ua.includes('Android')) os = 'Android'
  else if (ua.includes('iPhone') || ua.includes('iPad')) os = 'iOS'
  else if (ua.includes('Linux')) os = 'Linux'

  return os ? `${browser} on ${os}` : browser
}

export function base64urlToBuffer(raw: string): ArrayBuffer {
  const normalized = raw.replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized.padEnd(Math.ceil(normalized.length / 4) * 4, '=')
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i)
  }
  return bytes.buffer
}

export function bufferToBase64url(buf: ArrayBuffer | ArrayBufferView): string {
  const bytes =
    buf instanceof ArrayBuffer
      ? new Uint8Array(buf)
      : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength)
  let binary = ''
  for (let i = 0; i < bytes.byteLength; i += 1) {
    binary += String.fromCharCode(bytes[i])
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

interface RawDescriptor {
  id: string
  type: PublicKeyCredentialType
  transports?: AuthenticatorTransport[]
}

function decodeDescriptors(list: unknown): PublicKeyCredentialDescriptor[] | undefined {
  if (!Array.isArray(list)) return undefined
  return list.map((item) => {
    const d = item as RawDescriptor
    return {
      ...d,
      id: base64urlToBuffer(d.id),
    }
  })
}

export async function createPasskeyCredential(publicKeyOptions: WebAuthnJSON): Promise<WebAuthnJSON> {
  if (!isPasskeySupported()) {
    throw new Error('WebAuthn passkeys are not supported in this browser or context')
  }
  const userObj = (publicKeyOptions.user ?? {}) as Record<string, unknown>
  const parsedOptions: PublicKeyCredentialCreationOptions = {
    ...(publicKeyOptions as unknown as PublicKeyCredentialCreationOptions),
    challenge: base64urlToBuffer(String(publicKeyOptions.challenge ?? '')),
    user: {
      ...(userObj as unknown as PublicKeyCredentialUserEntity),
      id: base64urlToBuffer(String(userObj.id ?? '')),
    },
    excludeCredentials: decodeDescriptors(publicKeyOptions.excludeCredentials),
  }

  const cred = (await navigator.credentials.create({
    publicKey: parsedOptions,
  })) as PublicKeyCredential | null
  if (!cred) {
    throw new DOMException('Passkey creation cancelled', 'NotAllowedError')
  }
  const resp = cred.response as AuthenticatorAttestationResponse
  const transports = typeof resp.getTransports === 'function' ? resp.getTransports() : undefined
  const out: WebAuthnJSON = {
    id: cred.id,
    rawId: bufferToBase64url(cred.rawId),
    type: cred.type,
    response: {
      clientDataJSON: bufferToBase64url(resp.clientDataJSON),
      attestationObject: bufferToBase64url(resp.attestationObject),
      ...(transports && transports.length > 0 ? { transports } : {}),
    },
    clientExtensionResults: cred.getClientExtensionResults?.() ?? {},
  }
  if ('authenticatorAttachment' in cred && cred.authenticatorAttachment) {
    out.authenticatorAttachment = cred.authenticatorAttachment
  }
  return out
}

export async function getPasskeyAssertion(publicKeyOptions: WebAuthnJSON): Promise<WebAuthnJSON> {
  if (!isPasskeySupported()) {
    throw new Error('WebAuthn passkeys are not supported in this browser or context')
  }
  const parsedOptions: PublicKeyCredentialRequestOptions = {
    ...(publicKeyOptions as unknown as PublicKeyCredentialRequestOptions),
    challenge: base64urlToBuffer(String(publicKeyOptions.challenge ?? '')),
    allowCredentials: decodeDescriptors(publicKeyOptions.allowCredentials),
  }

  const cred = (await navigator.credentials.get({
    publicKey: parsedOptions,
  })) as PublicKeyCredential | null
  if (!cred) {
    throw new DOMException('Passkey sign-in cancelled', 'NotAllowedError')
  }
  const resp = cred.response as AuthenticatorAssertionResponse
  const responseObj: Record<string, unknown> = {
    clientDataJSON: bufferToBase64url(resp.clientDataJSON),
    authenticatorData: bufferToBase64url(resp.authenticatorData),
    signature: bufferToBase64url(resp.signature),
  }
  if (resp.userHandle && resp.userHandle.byteLength > 0) {
    responseObj.userHandle = bufferToBase64url(resp.userHandle)
  }
  const out: WebAuthnJSON = {
    id: cred.id,
    rawId: bufferToBase64url(cred.rawId),
    type: cred.type,
    response: responseObj,
    clientExtensionResults: cred.getClientExtensionResults?.() ?? {},
  }
  if ('authenticatorAttachment' in cred && cred.authenticatorAttachment) {
    out.authenticatorAttachment = cred.authenticatorAttachment
  }
  return out
}

export interface PasskeyErrorLabels {
  passkeyCancelled: string
  passkeyAlreadyRegistered: string
  passkeyInsecureContext: string
  passkeyFailed: string
}

export function formatWebAuthnError(err: unknown, labels: PasskeyErrorLabels): string {
  if (err && typeof err === 'object' && 'name' in err) {
    const name = String((err as { name?: unknown }).name)
    if (name === 'NotAllowedError' || name === 'AbortError') {
      return labels.passkeyCancelled
    }
    if (name === 'InvalidStateError') {
      return labels.passkeyAlreadyRegistered
    }
    if (name === 'SecurityError') {
      return labels.passkeyInsecureContext
    }
  }
  if (err instanceof Error && err.message) {
    return err.message
  }
  return labels.passkeyFailed
}
