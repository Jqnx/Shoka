<script lang="ts">
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import ReadingListDialogBody from './ReadingListDialogBody.svelte';

	let {
		open = $bindable(false),
		archiveId,
		archiveIds,
		onAdded,
		returnFocusTo
	}: {
		open?: boolean;
		archiveId?: string;
		archiveIds?: string[];
		onAdded?: () => void;
		returnFocusTo?: () => HTMLElement | null;
	} = $props();
</script>

<Dialog.Root bind:open>
	{#if open}
		{#key archiveId ?? 'bulk'}
			<ReadingListDialogBody
				{archiveId}
				{archiveIds}
				{returnFocusTo}
				onClose={() => (open = false)}
				onAdded={() => {
					open = false;
					onAdded?.();
				}}
			/>
		{/key}
	{/if}
</Dialog.Root>
