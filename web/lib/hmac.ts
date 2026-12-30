import { createHmac } from "crypto";

/** Match Go ingest.SignRequest — hex HMAC-SHA256 of timestamp + "." + raw body. */
export function signBody(secret: string, body: Buffer | string): string {
  return createHmac("sha256", secret).update(body).digest("hex");
}

export function signRequest(
  secret: string,
  timestamp: string,
  body: Buffer | string,
): string {
  return createHmac("sha256", secret)
    .update(timestamp)
    .update(".")
    .update(body)
    .digest("hex");
}

export const KEY_ID_HEADER = "X-Key-Id";
export const TIMESTAMP_HEADER = "X-Timestamp";

export function signatureHeaders(
  secret: string,
  keyId: string,
  body: Buffer | string,
): Record<string, string> {
  const timestamp = Math.floor(Date.now() / 1000).toString();
  const headers: Record<string, string> = {
    "X-Signature": signRequest(secret, timestamp, body),
    [TIMESTAMP_HEADER]: timestamp,
  };
  if (keyId) headers[KEY_ID_HEADER] = keyId;
  return headers;
}
