import type { PageServerLoad } from './$types';
import { redirect } from '@sveltejs/kit';

export const load: PageServerLoad = async ({ locals, cookies }) => {
	if (locals.user) {
		redirect(302, '/');
	}

	const hasPending =
		cookies.get('better-auth.two_factor') || cookies.get('__Secure-better-auth.two_factor');
	if (!hasPending) {
		redirect(302, '/login');
	}

	return {};
};
