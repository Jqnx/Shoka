import { betterAuth } from 'better-auth/minimal';
import { drizzleAdapter } from 'better-auth/adapters/drizzle';
import { sveltekitCookies } from 'better-auth/svelte-kit';
import { env } from '$env/dynamic/private';
import { getRequestEvent } from '$app/server';
import { db } from '$lib/server/db';
import { user as userTable } from '$lib/server/db/auth.schema';
import { admin, username } from 'better-auth/plugins';
import { twoFactor } from 'better-auth/plugins/two-factor';
import { passkey } from '@better-auth/passkey';
import { ac, ADMIN_ROLE, DEFAULT_ROLE, roles } from '$lib/auth/permissions';
import { APIError } from 'better-auth';
import { createAuthMiddleware } from 'better-auth/api';
import { count, eq } from 'drizzle-orm';
import { activityActor, recordActivity } from '$lib/server/activity';

async function activityUserForSession(userId: string) {
	try {
		const [row] = await db
			.select({
				id: userTable.id,
				name: userTable.name,
				username: userTable.username,
				email: userTable.email,
				role: userTable.role,
				twoFactorEnabled: userTable.twoFactorEnabled
			})
			.from(userTable)
			.where(eq(userTable.id, userId))
			.limit(1);
		return row ?? null;
	} catch (error) {
		console.error('Failed to look up activity actor', userId, error);
		return null;
	}
}

export const auth = betterAuth({
	baseURL: env.ORIGIN,
	secret: env.BETTER_AUTH_SECRET,
	database: drizzleAdapter(db, { provider: 'sqlite' }),
	emailAndPassword: { enabled: true },
	databaseHooks: {
		user: {
			create: {
				// Root-level hooks run after plugin hooks, so this overrides the
				// admin plugin's defaultRole and the very first account owns the
				// instance. Every later signup keeps `user`.
				//
				// Check-then-act with no transaction: two simultaneous first
				// signups could both be promoted. Left alone because there is
				// nothing to protect yet on a fresh instance.
				before: async (user) => {
					const [{ total }] = await db.select({ total: count() }).from(userTable);
					if (total > 0) return;
					return { data: { ...user, role: ADMIN_ROLE } };
				}
			}
		},
		session: {
			create: {
				after: async (session, ctx) => {
					const path = ctx?.path;
					const isSignInPath = path === '/sign-in/username' || path === '/sign-in/email';
					const isSignUpPath = path === '/sign-up/email';
					const isCompletedChallenge =
						path === '/two-factor/verify-totp' ||
						path === '/two-factor/verify-backup-code' ||
						path === '/passkey/verify-authentication';
					if (!isSignInPath && !isSignUpPath && !isCompletedChallenge) return;

					const row = await activityUserForSession(session.userId);
					if (!row) return;

					if (isSignUpPath) {
						const actor = activityActor(row);
						await recordActivity({
							type: 'auth.account_registered',
							severity: 'info',
							message:
								row.role === ADMIN_ROLE
									? 'Created the first administrator account'
									: `Registered account ${actor.actorName}`,
							...actor
						});
						return;
					}

					if (
						(isSignInPath && row.twoFactorEnabled) ||
						(path === '/two-factor/verify-totp' && ctx?.context?.session)
					) {
						return;
					}

					await recordActivity({
						type: 'auth.signed_in',
						severity: 'info',
						message: 'Signed in',
						...activityActor(row)
					});
				}
			},
			delete: {
				before: async (session, ctx) => {
					if (ctx?.path !== '/sign-out') return;

					const row = await activityUserForSession(session.userId);
					if (!row) return;

					await recordActivity({
						type: 'auth.signed_out',
						severity: 'info',
						message: 'Signed out',
						...activityActor(row)
					});
				}
			}
		}
	},
	hooks: {
		after: createAuthMiddleware(async (ctx) => {
			if (ctx.path !== '/sign-in/username' && ctx.path !== '/sign-in/email') return;
			if (!(ctx.context.returned instanceof APIError)) return;

			const body = (ctx.body ?? {}) as { username?: unknown; email?: unknown };
			const attempted =
				typeof body.username === 'string' && body.username.trim()
					? body.username.trim()
					: typeof body.email === 'string' && body.email.trim()
						? body.email.trim()
						: 'unknown';

			await recordActivity({
				type: 'auth.sign_in_failed',
				severity: 'warning',
				message: `Failed sign-in for ${attempted}`,
				actorName: attempted
			});
		})
	},
	plugins: [
		username(),
		admin({ ac, roles, defaultRole: DEFAULT_ROLE, adminRoles: [ADMIN_ROLE] }),
		twoFactor({ issuer: 'Shoka' }),
		passkey({
			rpName: 'Shoka',
			origin: env.ORIGIN,
			authenticatorSelection: { residentKey: 'required' }
		}),
		sveltekitCookies(getRequestEvent) // make sure this is the last plugin in the array
	]
});
