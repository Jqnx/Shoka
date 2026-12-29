/** Returns the parsed JSON body when the response succeeded, otherwise the supplied fallback. */
export async function jsonOr<T>(response: Response, fallback: T): Promise<T> {
	return response.ok ? ((await response.json()) as T) : fallback;
}

/** Extracts the `message` field from a backend `response.Error` JSON body, falling back if the body isn't JSON or doesn't have one. */
export async function errorMessage(res: Response, fallback: string): Promise<string> {
	try {
		const body = await res.json();
		return typeof body?.message === 'string' ? body.message : fallback;
	} catch {
		return fallback;
	}
}
