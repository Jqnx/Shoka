<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import ListPagination from '$lib/components/ListPagination.svelte';
	import { errorMessage } from '$lib/api';
	import type { Archive, Imageset } from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';
	import { enhance, applyAction } from '$app/forms';
	import { goto, invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { ChevronLeft, Ellipsis, List, Pencil, Trash2, X } from '@lucide/svelte';

	let { data } = $props();

	let renameOpen = $state(false);
	let renameName = $state('');
	let renameError = $state<string | null>(null);
	let renaming = $state(false);

	let deleteOpen = $state(false);
	let deleteError = $state<string | null>(null);
	let deleting = $state(false);

	let removingKey = $state<string | null>(null);
	let removeError = $state<string | null>(null);
	let headerMenuTrigger = $state<HTMLElement | null>(null);
	let returnFocusTo = $state<HTMLElement | null>(null);

	function openRename() {
		returnFocusTo = headerMenuTrigger;
		renameName = data.list.name;
		renameError = null;
		renameOpen = true;
	}

	function openDelete() {
		returnFocusTo = headerMenuTrigger;
		deleteError = null;
		deleteOpen = true;
	}

	function restoreDialogFocus(event: { preventDefault: () => void }) {
		const target = returnFocusTo?.isConnected ? returnFocusTo : headerMenuTrigger;

		if (!target) return;

		event.preventDefault();
		target.focus();
	}

	function handleRenameOpenChange(open: boolean) {
		if (!open && renaming) {
			renameOpen = true;
			return;
		}
	}

	function handleDeleteOpenChange(open: boolean) {
		if (!open && deleting) {
			deleteOpen = true;
			return;
		}
	}

	async function removeWork(kind: PageWorkKind, itemId: string) {
		if (removingKey !== null) return;

		const key = `${kind}:${itemId}`;
		const workKind = workKinds[kind];
		const failure = `Failed to remove ${workKind.itemWord} from reading list.`;

		removingKey = key;
		removeError = null;

		try {
			const res = await fetch(
				`/api/reading-lists/${encodeURIComponent(data.list.id)}/${workKind.relationSegment}/${encodeURIComponent(itemId)}`,
				{ method: 'DELETE' }
			);

			if (!res.ok) {
				removeError = await errorMessage(res, failure);
				if (res.status === 404) {
					try {
						await invalidateAll();
					} catch {
						// Keep the server's removal error; the list will refresh on the next load.
					}
				}
				return;
			}
		} catch {
			removeError = failure;
			return;
		} finally {
			removingKey = null;
		}

		// The item is already removed; a failed page reload must not report
		// the removal itself as failed.
		try {
			await invalidateAll();
		} catch {
			// The removed item will disappear on the next successful load.
		}
	}

	function goToPage(value: number) {
		const params = new URLSearchParams(page.url.searchParams);
		params.set('page', String(value));
		goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
	}
</script>

<svelte:head>
	<title>{data.list.name} | Shoka</title>
</svelte:head>

{#snippet workGrid(kind: PageWorkKind, items: (Archive | Imageset)[])}
	<div
		class="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8"
	>
		{#each items as item (item.id)}
			<div
				class="group/card relative rounded-lg transition-all hover:-translate-y-0.5 hover:shadow-md"
			>
				<ArchiveCard archive={item} {kind} lift={false} />
				<Button
					type="button"
					variant="secondary"
					size="icon-sm"
					class="pointer-events-none absolute top-2.5 left-1.5 z-10 opacity-0 group-hover/card:pointer-events-auto group-hover/card:opacity-100 focus-visible:pointer-events-auto focus-visible:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:opacity-100"
					aria-label={`Remove ${item.title} from reading list`}
					disabled={removingKey !== null}
					onclick={(event) => {
						event.preventDefault();
						event.stopPropagation();
						void removeWork(kind, item.id);
					}}
				>
					<X class="size-3.5" />
				</Button>
			</div>
		{/each}
	</div>
{/snippet}

<Sidebar.Provider open={false}>
	<Sidebar.Inset class="bg-transparent">
		<div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6">
			<div class="flex min-w-0 items-center gap-2">
				<Button
					href={resolve('/reading-lists')}
					variant="ghost"
					size="icon-sm"
					aria-label="Back to reading lists"
				>
					<ChevronLeft class="size-4" />
				</Button>
				<h1 class="truncate text-base font-semibold">{data.list.name}</h1>
				<span class="shrink-0 text-sm text-muted-foreground">
					{data.list.archive_count + data.list.imageset_count}
					{data.list.archive_count + data.list.imageset_count === 1 ? 'item' : 'items'}
				</span>
			</div>
			<DropdownMenu.Root>
				<DropdownMenu.Trigger>
					{#snippet child({ props })}
						<Button
							{...props}
							bind:ref={headerMenuTrigger}
							variant="outline"
							size="icon"
							aria-label="Reading list actions"
						>
							<Ellipsis class="size-4" />
						</Button>
					{/snippet}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content align="end" class="w-auto min-w-36">
					<DropdownMenu.Item onSelect={openRename}>
						<Pencil />
						Rename
					</DropdownMenu.Item>
					<DropdownMenu.Item variant="destructive" onSelect={openDelete}>
						<Trash2 />
						Delete
					</DropdownMenu.Item>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
		</div>

		<div class="px-4 py-4 sm:px-6">
			{#if removeError}
				<p class="mb-3 text-sm text-destructive" role="alert">{removeError}</p>
			{/if}

			{#if data.archives.length === 0 && data.imagesets.length === 0}
				<div class="flex flex-col items-center justify-center py-24 text-center">
					<List class="mb-3 size-10 text-muted-foreground/40" />
					<p class="text-base font-medium text-foreground">This reading list is empty</p>
					<p class="mt-1 text-sm text-muted-foreground">
						Add archives or image sets from their detail pages or right-click menus.
					</p>
				</div>
			{:else}
				{#if data.archives.length > 0}
					{#if data.imagesets.length > 0}
						<h2 class="mb-3 text-sm font-semibold">Archives</h2>
					{/if}
					{@render workGrid('archive', data.archives)}
				{/if}

				{#if data.imagesets.length > 0}
					<h2 class="mt-6 mb-3 text-sm font-semibold">Image sets</h2>
					{@render workGrid('imageset', data.imagesets)}
				{/if}

				<ListPagination
					count={Math.max(data.total, data.imagesetTotal)}
					perPage={data.limit}
					page={data.page}
					onPageChange={goToPage}
				/>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

<Dialog.Root bind:open={renameOpen} onOpenChange={handleRenameOpenChange}>
	<Dialog.Content
		onCloseAutoFocus={restoreDialogFocus}
		showCloseButton={!renaming}
		onEscapeKeydown={(event) => {
			if (renaming) event.preventDefault();
		}}
		onInteractOutside={(event) => {
			if (renaming) event.preventDefault();
		}}
	>
		<Dialog.Header>
			<Dialog.Title>Rename list</Dialog.Title>
			<Dialog.Description>Give this reading list a new name.</Dialog.Description>
		</Dialog.Header>

		<form
			method="POST"
			action="?/rename"
			use:enhance={() => {
				renaming = true;
				renameError = null;
				return async ({ result, update }) => {
					renaming = false;
					if (result.type === 'failure') {
						renameError =
							(result.data?.error as string | undefined) ?? 'Failed to rename reading list.';
						if (result.status === 404) await invalidateAll();
						return;
					}
					if (result.type === 'success') {
						await update();
						renameOpen = false;
						return;
					}
					await applyAction(result);
				};
			}}
		>
			<div class="flex flex-col gap-1.5">
				<label for="rename-reading-list" class="text-xs font-medium">Name</label>
				<Input
					id="rename-reading-list"
					name="name"
					bind:value={renameName}
					maxlength={64}
					required
				/>
				{#if renameError}
					<p class="text-sm text-destructive" role="alert">{renameError}</p>
				{/if}
			</div>
			<Dialog.Footer class="mt-4">
				<Button
					type="button"
					variant="outline"
					disabled={renaming}
					onclick={() => (renameOpen = false)}
				>
					Cancel
				</Button>
				<Button type="submit" disabled={renaming}>
					{renaming ? 'Saving…' : 'Save name'}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

<AlertDialog.Root bind:open={deleteOpen} onOpenChange={handleDeleteOpenChange}>
	<AlertDialog.Content
		onCloseAutoFocus={restoreDialogFocus}
		onEscapeKeydown={(event) => {
			if (deleting) event.preventDefault();
		}}
		onInteractOutside={(event) => {
			if (deleting) event.preventDefault();
		}}
	>
		<AlertDialog.Header>
			<AlertDialog.Title>Delete "{data.list.name}"?</AlertDialog.Title>
			<AlertDialog.Description>
				This removes the reading list. Its archives and image sets are not deleted.
			</AlertDialog.Description>
		</AlertDialog.Header>
		<form
			method="POST"
			action="?/delete"
			use:enhance={() => {
				deleting = true;
				deleteError = null;
				return async ({ result }) => {
					deleting = false;
					if (result.type === 'failure') {
						deleteError =
							(result.data?.error as string | undefined) ?? 'Failed to delete reading list.';
						if (result.status === 404) await invalidateAll();
						return;
					}
					await applyAction(result);
				};
			}}
		>
			{#if deleteError}
				<p class="py-2 text-sm text-destructive" role="alert">{deleteError}</p>
			{/if}
			<AlertDialog.Footer>
				<Button
					type="button"
					variant="outline"
					disabled={deleting}
					onclick={() => (deleteOpen = false)}
				>
					Cancel
				</Button>
				<AlertDialog.Action type="submit" variant="destructive" disabled={deleting}>
					{deleting ? 'Deleting…' : 'Delete'}
				</AlertDialog.Action>
			</AlertDialog.Footer>
		</form>
	</AlertDialog.Content>
</AlertDialog.Root>
