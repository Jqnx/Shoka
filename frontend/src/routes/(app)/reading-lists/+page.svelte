<script lang="ts">
	import * as AlertDialog from '$lib/components/ui/alert-dialog/index.js';
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import ReadingListThumbnail from '$lib/components/ReadingListThumbnail.svelte';
	import { enhance, applyAction } from '$app/forms';
	import { invalidateAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { Ellipsis, List, Pencil, Plus, Trash2 } from '@lucide/svelte';
	import type { ReadingList } from '$lib/types';

	let { data } = $props();

	let editOpen = $state(false);
	let editMode = $state<'create' | 'rename'>('create');
	let editId = $state('');
	let editName = $state('');
	let editError = $state<string | null>(null);
	let saving = $state(false);

	let deleteOpen = $state(false);
	let deleteTarget = $state<ReadingList | null>(null);
	let deleteError = $state<string | null>(null);
	let deleting = $state(false);
	let createButton = $state<HTMLElement | null>(null);
	let lastMenuTrigger = $state<HTMLElement | null>(null);
	let returnFocusTo = $state<HTMLElement | null>(null);

	function rememberMenuTrigger(event: Event) {
		if (event.currentTarget instanceof HTMLElement) {
			lastMenuTrigger = event.currentTarget;
		}
	}

	function openCreate() {
		returnFocusTo = createButton;
		editMode = 'create';
		editId = '';
		editName = '';
		editError = null;
		editOpen = true;
	}

	function openRename(list: ReadingList) {
		returnFocusTo = lastMenuTrigger ?? createButton;
		editMode = 'rename';
		editId = list.id;
		editName = list.name;
		editError = null;
		editOpen = true;
	}

	function openDelete(list: ReadingList) {
		returnFocusTo = lastMenuTrigger ?? createButton;
		deleteTarget = list;
		deleteError = null;
		deleteOpen = true;
	}

	function restoreDialogFocus(event: { preventDefault: () => void }) {
		const target = returnFocusTo?.isConnected ? returnFocusTo : createButton;

		if (!target) return;

		event.preventDefault();
		target.focus();
	}

	function handleEditOpenChange(open: boolean) {
		if (!open && saving) {
			editOpen = true;
			return;
		}
	}

	function handleDeleteOpenChange(open: boolean) {
		if (!open && deleting) {
			deleteOpen = true;
			return;
		}
	}
</script>

<svelte:head>
	<title>Reading lists | Shoka</title>
</svelte:head>

<Sidebar.Provider open={false}>
	<Sidebar.Inset class="bg-transparent">
		<div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6">
			<h1 class="text-base font-semibold">Reading lists</h1>
			<Button bind:ref={createButton} size="sm" class="gap-1.5" onclick={openCreate}>
				<Plus class="size-3.5" />
				New list
			</Button>
		</div>

		<div class="px-4 py-4 sm:px-6">
			{#if data.lists.length === 0}
				<div class="flex flex-col items-center justify-center py-24 text-center">
					<List class="mb-3 size-10 text-muted-foreground/40" />
					<p class="text-base font-medium text-foreground">No reading lists yet</p>
					<p class="mt-1 text-sm text-muted-foreground">
						Create a list to group archives and image sets for later.
					</p>
				</div>
			{:else}
				<div
					class="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8"
				>
					{#each data.lists as list (list.id)}
						<div class="relative rounded-lg transition-all hover:-translate-y-0.5 hover:shadow-md">
							<a
								href={resolve(`/reading-lists/${list.id}`)}
								class="flex h-full flex-col overflow-hidden rounded-lg border border-border bg-card"
							>
								<div class="relative aspect-[2/3] w-full overflow-hidden bg-muted">
									<ReadingListThumbnail previews={list.previews ?? []} />
								</div>
								<div class="flex flex-1 flex-col gap-1 p-2">
									<p class="line-clamp-2 text-xs leading-tight font-medium">{list.name}</p>
									<p class="mt-auto text-xs text-muted-foreground">
										{list.archive_count + list.imageset_count}
										{list.archive_count + list.imageset_count === 1 ? 'item' : 'items'}
									</p>
								</div>
							</a>
							<DropdownMenu.Root>
								<DropdownMenu.Trigger>
									{#snippet child({ props })}
										<Button
											{...props}
											onfocus={rememberMenuTrigger}
											onpointerenter={rememberMenuTrigger}
											variant="secondary"
											size="icon-sm"
											class="absolute top-1.5 right-1.5 z-10"
											aria-label={`Actions for ${list.name}`}
										>
											<Ellipsis class="size-3.5" />
										</Button>
									{/snippet}
								</DropdownMenu.Trigger>
								<DropdownMenu.Content align="end" class="w-auto min-w-36">
									<DropdownMenu.Item onSelect={() => openRename(list)}>
										<Pencil />
										Rename
									</DropdownMenu.Item>
									<DropdownMenu.Item variant="destructive" onSelect={() => openDelete(list)}>
										<Trash2 />
										Delete
									</DropdownMenu.Item>
								</DropdownMenu.Content>
							</DropdownMenu.Root>
						</div>
					{/each}
				</div>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

<Dialog.Root bind:open={editOpen} onOpenChange={handleEditOpenChange}>
	<Dialog.Content
		onCloseAutoFocus={restoreDialogFocus}
		showCloseButton={!saving}
		onEscapeKeydown={(event) => {
			if (saving) event.preventDefault();
		}}
		onInteractOutside={(event) => {
			if (saving) event.preventDefault();
		}}
	>
		<Dialog.Header>
			<Dialog.Title>{editMode === 'create' ? 'New list' : 'Rename list'}</Dialog.Title>
			<Dialog.Description>
				{editMode === 'create'
					? 'Name this reading list so you can add archives and image sets to it.'
					: 'Give this reading list a new name.'}
			</Dialog.Description>
		</Dialog.Header>

		<form
			method="POST"
			action={editMode === 'create' ? '?/create' : '?/rename'}
			use:enhance={() => {
				saving = true;
				editError = null;
				return async ({ result, update }) => {
					saving = false;
					if (result.type === 'failure') {
						editError =
							(result.data?.error as string | undefined) ??
							(editMode === 'create'
								? 'Failed to create reading list.'
								: 'Failed to rename reading list.');
						if (result.status === 404) await invalidateAll();
						return;
					}
					if (result.type === 'success') {
						await update();
						editName = '';
						editOpen = false;
						return;
					}
					await applyAction(result);
				};
			}}
		>
			{#if editMode === 'rename'}
				<input type="hidden" name="id" value={editId} />
			{/if}
			<div class="flex flex-col gap-1.5">
				<label for="reading-list-name" class="text-xs font-medium">Name</label>
				<Input
					id="reading-list-name"
					name="name"
					bind:value={editName}
					maxlength={64}
					placeholder="Read next"
					required
				/>
				{#if editError}
					<p class="text-sm text-destructive" role="alert">{editError}</p>
				{/if}
			</div>

			<Dialog.Footer class="mt-4">
				<Button
					type="button"
					variant="outline"
					disabled={saving}
					onclick={() => (editOpen = false)}
				>
					Cancel
				</Button>
				<Button type="submit" disabled={saving}>
					{saving ? 'Saving…' : editMode === 'create' ? 'Create list' : 'Save name'}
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
			<AlertDialog.Title>Delete "{deleteTarget?.name}"?</AlertDialog.Title>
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
				return async ({ result, update }) => {
					deleting = false;
					if (result.type === 'failure') {
						deleteError =
							(result.data?.error as string | undefined) ?? 'Failed to delete reading list.';
						if (result.status === 404) await invalidateAll();
						return;
					}
					if (result.type === 'success') {
						returnFocusTo = createButton;
						await update();
						deleteOpen = false;
						deleteTarget = null;
						return;
					}
					await applyAction(result);
				};
			}}
		>
			<input type="hidden" name="id" value={deleteTarget?.id ?? ''} />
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
