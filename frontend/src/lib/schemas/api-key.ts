import { z } from 'zod';

export const API_KEY_EXPIRY_VALUES = ['30', '60', '90', 'never'] as const;

export type ApiKeyExpiry = (typeof API_KEY_EXPIRY_VALUES)[number];

export const createApiKeySchema = z.object({
	name: z
		.string()
		.trim()
		.min(1, { error: 'Name is required' })
		.max(64, { error: 'Name must be at most 64 characters' }),
	scopes: z.array(z.enum(['read', 'write'])).min(1, { error: 'Pick at least one scope' }),
	expiry: z.enum(API_KEY_EXPIRY_VALUES, { error: 'Choose an expiry period' })
});

export const revokeApiKeySchema = z.object({
	id: z.string().min(1, { error: 'Invalid API key id' }).max(32, { error: 'Invalid API key id' })
});
