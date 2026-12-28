import type { Actions, PageServerLoad } from './$types';
import { redirect, fail } from '@sveltejs/kit';
import { auth } from '$lib/server/auth';
import { APIError } from 'better-auth';
import { setError, superValidate } from 'sveltekit-superforms';
import { zod4 } from 'sveltekit-superforms/adapters';
import { loginSchema } from '$lib/schemas/login';
import { isSignupEnabled } from '$lib/server/instance-settings';

export const load: PageServerLoad = async (event) => {
	if (event.locals.user) {
		redirect(302, '/');
	}

	return {
		form: await superValidate(zod4(loginSchema)),
		signupEnabled: await isSignupEnabled()
	};
};

export const actions: Actions = {
	default: async (event) => {
		const form = await superValidate(event, zod4(loginSchema));
		const data = form.data;

		if (!form.valid) {
			return fail(400, { form });
		}

		let result: unknown;
		try {
			result = await auth.api.signInUsername({
				body: {
					username: data.username,
					password: data.password,
					rememberMe: data.rememberMe
				}
			});
		} catch (e) {
			// Anything that isn't an APIError is a bug, not a bad login: letting it
			// fall through would redirect to '/', which the layout guard bounces
			// back to /login with no explanation.
			if (!(e instanceof APIError)) throw e;

			switch (e.body?.code) {
				case 'USERNAME_IS_INVALID':
					setError(form, 'username', 'Invalid username');
					break;
				default:
					setError(form, 'password', 'Invalid username or password');
			}
			return { form };
		}

		if (
			result &&
			typeof result === 'object' &&
			'twoFactorRedirect' in result &&
			result.twoFactorRedirect
		) {
			redirect(302, '/2fa');
		}
		redirect(302, '/');
	}
};
