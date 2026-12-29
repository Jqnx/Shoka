<script lang="ts">
	import { page } from '$app/state';
	import { enhance } from '$app/forms';
	import { cn } from '$lib/utils.js';
	import PageWorkDetail from '$lib/components/PageWorkDetail.svelte';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import { RefreshCw } from '@lucide/svelte';
	import { can } from '$lib/auth/permissions';
	import { safeReturnPath } from '$lib/navigation';

	let { data, form } = $props();
	const is = $derived(data.imageset);

	const canDelete = $derived(can(page.data.user, { imageset: ['delete'] }));
	const canSetCover = $derived(can(page.data.user, { imageset: ['cover'] }));
	const canGenerateThumbnails = $derived(can(page.data.user, { imageset: ['thumbnail'] }));
	const canRefreshMetadata = $derived(can(page.data.user, { metadata: ['fetch'] }));

	let refreshingMetadata = $state(false);

	const fromParam = $derived(safeReturnPath(page.url.searchParams.get('from')));
	const library = $derived(data.libraries.find((l) => l.id === is.library_id));
	const backHref = $derived(fromParam || `/${is.library_id}`);

	function destinationLabel(from: string): string {
		if (from === '/') return 'Home';
		if (from === '/search' || from.startsWith('/search?')) return 'Search';
		if (from === '/favorites' || from.startsWith('/favorites?')) return 'Favorites';
		if (from === '/reading-lists' || from.startsWith('/reading-lists/')) return 'Reading lists';

		const segment = from.match(/^\/([^/?#]+)/)?.[1];
		return segment ? (data.libraries.find((l) => l.id === segment)?.name ?? 'Back') : 'Back';
	}

	const backLabel = $derived(
		fromParam ? destinationLabel(fromParam) : (library?.name ?? 'Image sets')
	);
	const formError = $derived(form && 'action' in form && 'error' in form ? form.error : null);
</script>

<PageWorkDetail
	kind="imageset"
	work={is}
	{backHref}
	{backLabel}
	{fromParam}
	{canDelete}
	{canSetCover}
	{canGenerateThumbnails}
	deleteAction="deleteImageset"
	deleteNoun="image set"
	deleteFileLabel="Also delete the files from disk"
	{formError}
>
	{#snippet menuExtras()}
		{#if canRefreshMetadata}
			<form
				method="POST"
				action="?/refreshMetadata"
				use:enhance={() => {
					refreshingMetadata = true;
					return async ({ update }) => {
						refreshingMetadata = false;
						await update();
					};
				}}
			>
				<DropdownMenu.Item disabled={refreshingMetadata}>
					{#snippet child({ props })}
						<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
							<RefreshCw class={refreshingMetadata ? 'animate-spin' : ''} />
							{refreshingMetadata ? 'Refreshing…' : 'Refresh metadata'}
						</button>
					{/snippet}
				</DropdownMenu.Item>
			</form>
		{/if}
	{/snippet}
</PageWorkDetail>
