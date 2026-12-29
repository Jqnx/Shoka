function hasUnsafeCharacters(value: string): boolean {
	for (let index = 0; index < value.length; index++) {
		const code = value.charCodeAt(index);
		if (code < 0x21 || code > 0x7e) return true;
	}

	return false;
}

// Rejects absolute, protocol-relative, backslash, control, whitespace, and
// non-ASCII paths so a `from` parameter is safe both in links and redirect
// Location headers.
export function safeReturnPath(value: string | null | undefined, fallback = ''): string {
	if (
		!value ||
		!value.startsWith('/') ||
		value.startsWith('//') ||
		value.includes('\\') ||
		hasUnsafeCharacters(value)
	) {
		return fallback;
	}

	return value;
}
