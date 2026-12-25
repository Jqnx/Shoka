import { z } from 'zod';

export const createApiKeySchema = z.object({
	name: z
		.string()
		.trim()
		.min(1, { error: 'Name is required' })
		.max(64, { error: 'Name must be at most 64 characters' }),
	scopes: z.array(z.enum(['read', 'write'])).min(1, { error: 'Pick at least one scope' }),
	expires_at: z
		.string()
		.optional()
		.refine((value) => !value || /^\d{4}-\d{2}-\d{2}$/.test(value), {
			error: 'Enter a valid expiry date'
		})
});

export const revokeApiKeySchema = z.object({
	id: z.string().min(1, { error: 'Invalid API key id' }).max(32, { error: 'Invalid API key id' })
});
