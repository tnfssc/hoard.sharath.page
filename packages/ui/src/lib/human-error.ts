/**
 * Map unknown errors to short human copy. Core API errors (HoardApiError)
 * carry messages the server wrote for people, so they pass through; anything
 * else (bugs, framework errors) never leaks its text.
 */
export function humanError(err: unknown, fallback = "Something went wrong. Try again."): string {
  if (isApiError(err)) {
    if (err.code === "unauthenticated") return "Your session ended. Sign in again.";
    if (err.code === "forbidden") return "You don't have access to this. Check your role and try again.";
    if (err.code === "internal") return fallback;
    return err.message || fallback;
  }
  return fallback;
}

export interface ApiErrorLike {
  name: "HoardApiError";
  status: number;
  code: string;
  message: string;
}

/** Duck-typed so this package needs no dependency on @hoard/sdk. */
export function isApiError(err: unknown): err is ApiErrorLike {
  return (
    err instanceof Error &&
    err.name === "HoardApiError" &&
    typeof (err as Partial<ApiErrorLike>).code === "string" &&
    typeof (err as Partial<ApiErrorLike>).status === "number"
  );
}

/** True when err is a core API error with one of the given codes. */
export function hasErrorCode(err: unknown, ...codes: string[]): boolean {
  return isApiError(err) && codes.includes(err.code);
}
