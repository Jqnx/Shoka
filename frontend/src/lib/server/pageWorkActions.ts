import { fail, redirect } from '@sveltejs/kit';
import type { Permissions } from '$lib/auth/permissions';
import type { PageWorkKind } from '$lib/workKind';
import { errorMessage } from '$lib/server/api';
import { guard } from '$lib/server/guard';
import { safeReturnPath } from '$lib/navigation';

type ActionEvent = {
	request: Request;
	fetch: typeof fetch;
	params: { id: string };
	url: URL;
	locals: App.Locals;
};

function kindPermissions(kind: PageWorkKind, action: 'cover' | 'delete'): Permissions {
	return kind === 'archive' ? { archive: [action] } : { imageset: [action] };
}

async function updateFavorite(event: ActionEvent, apiBase: string) {
	const form = await event.request.formData();
	const wasFavorited = form.get('favorited') === 'true';

	const res = await event.fetch(`${apiBase}/${event.params.id}/favorite`, {
		method: wasFavorited ? 'DELETE' : 'PUT'
	});
	if (!res.ok) {
		return fail(res.status, {
			action: 'toggleFavorite' as const,
			error: await errorMessage(res, 'Failed to update favorite.')
		});
	}

	return { action: 'toggleFavorite' as const, success: true };
}

async function setRating(event: ActionEvent, apiBase: string) {
	const form = await event.request.formData();
	const rating = Number(form.get('rating'));
	if (!Number.isInteger(rating) || rating < 1 || rating > 5) {
		return fail(400, { action: 'setRating' as const, error: 'Rating must be between 1 and 5.' });
	}

	const res = await event.fetch(`${apiBase}/${event.params.id}/rating`, {
		method: 'PUT',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ rating })
	});
	if (!res.ok) {
		return fail(res.status, {
			action: 'setRating' as const,
			error: await errorMessage(res, 'Failed to set rating.')
		});
	}

	return { action: 'setRating' as const, success: true };
}

async function clearRating(event: ActionEvent, apiBase: string) {
	const res = await event.fetch(`${apiBase}/${event.params.id}/rating`, { method: 'DELETE' });
	if (!res.ok) {
		return fail(res.status, {
			action: 'clearRating' as const,
			error: await errorMessage(res, 'Failed to clear rating.')
		});
	}

	return { action: 'clearRating' as const, success: true };
}

async function markRead(event: ActionEvent, apiBase: string) {
	const form = await event.request.formData();
	const pageCount = Number(form.get('page_count'));
	if (!Number.isInteger(pageCount) || pageCount < 1) {
		return fail(400, { action: 'markRead' as const, error: 'Invalid page count.' });
	}

	const res = await event.fetch(`${apiBase}/${event.params.id}/progress`, {
		method: 'PUT',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ page: pageCount - 1, completed: true })
	});
	if (!res.ok) {
		return fail(res.status, {
			action: 'markRead' as const,
			error: await errorMessage(res, 'Failed to mark as read.')
		});
	}

	return { action: 'markRead' as const, success: true };
}

async function markUnread(event: ActionEvent, apiBase: string) {
	const res = await event.fetch(`${apiBase}/${event.params.id}/progress`, { method: 'DELETE' });
	if (!res.ok) {
		return fail(res.status, {
			action: 'markUnread' as const,
			error: await errorMessage(res, 'Failed to mark as unread.')
		});
	}

	return { action: 'markUnread' as const, success: true };
}

async function resetCover(event: ActionEvent, apiBase: string, kind: PageWorkKind) {
	const denied = guard(
		event.locals.user,
		kindPermissions(kind, 'cover'),
		'resetCover',
		'You cannot change covers.'
	);
	if (denied) return denied;

	const res = await event.fetch(`${apiBase}/${event.params.id}/cover`, {
		method: 'PUT',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ page: 0 })
	});
	if (!res.ok) {
		return fail(res.status, {
			action: 'resetCover' as const,
			error: await errorMessage(res, 'Failed to reset cover.')
		});
	}

	return { action: 'resetCover' as const, success: true };
}

async function refreshMetadata(event: ActionEvent, apiBase: string) {
	const denied = guard(
		event.locals.user,
		{ metadata: ['fetch'] },
		'refreshMetadata',
		'You cannot refresh metadata.'
	);
	if (denied) return denied;

	const res = await event.fetch(`${apiBase}/${event.params.id}/metadata`, { method: 'POST' });
	if (!res.ok) {
		return fail(res.status, {
			action: 'refreshMetadata' as const,
			error: await errorMessage(res, 'Failed to refresh metadata.')
		});
	}

	return { action: 'refreshMetadata' as const, success: true };
}

export function createPageWorkActions(apiBase: string, kind: PageWorkKind) {
	return {
		markRead: (event: ActionEvent) => markRead(event, apiBase),
		markUnread: (event: ActionEvent) => markUnread(event, apiBase),
		toggleFavorite: (event: ActionEvent) => updateFavorite(event, apiBase),
		setRating: (event: ActionEvent) => setRating(event, apiBase),
		clearRating: (event: ActionEvent) => clearRating(event, apiBase),
		resetCover: (event: ActionEvent) => resetCover(event, apiBase, kind)
	};
}

export function refreshMetadataAction(apiBase: string) {
	return (event: ActionEvent) => refreshMetadata(event, apiBase);
}

export type DeleteWorkActionConfig = {
	apiBase: string;
	kind: PageWorkKind;
	action: 'deleteArchive' | 'deleteImageset';
	guardMessage: string;
	failureMessage: string;
	useLibraryFallback: boolean;
};

export async function deleteWorkAction(event: ActionEvent, config: DeleteWorkActionConfig) {
	const denied = guard(
		event.locals.user,
		kindPermissions(config.kind, 'delete'),
		config.action,
		config.guardMessage
	);
	if (denied) return denied;

	const form = await event.request.formData();
	const deleteFile = form.get('delete_file') === 'true';
	const from = form.get('from');
	const target =
		(typeof from === 'string' ? safeReturnPath(from, '') : '') ||
		safeReturnPath(event.url.searchParams.get('from'), '');

	let fallback = '/';

	if (config.useLibraryFallback) {
		const current = await event.fetch(`${config.apiBase}/${event.params.id}`);
		if (current.ok) {
			const work = (await current.json()) as { library_id: string };
			fallback = `/${work.library_id}`;
		}
	}

	const res = await event.fetch(`${config.apiBase}/${event.params.id}?delete_file=${deleteFile}`, {
		method: 'DELETE'
	});
	if (!res.ok) {
		return fail(res.status, {
			action: config.action,
			error: await errorMessage(res, config.failureMessage)
		});
	}

	redirect(303, target || fallback);
}
