<script lang="ts">
	import * as Pagination from '$lib/components/ui/pagination';

	let {
		count,
		perPage,
		page,
		onPageChange
	}: {
		count: number;
		perPage: number;
		page: number;
		onPageChange: (page: number) => void;
	} = $props();
</script>

{#if count > perPage}
	<div class="mt-8">
		<Pagination.Root {count} {perPage} {page} {onPageChange}>
			{#snippet children({ pages })}
				<Pagination.Content>
					<Pagination.Item>
						<Pagination.Previous />
					</Pagination.Item>
					{#each pages as p (p.key)}
						{#if p.type === 'ellipsis'}
							<Pagination.Item>
								<Pagination.Ellipsis />
							</Pagination.Item>
						{:else}
							<Pagination.Item>
								<Pagination.Link page={p} isActive={page === p.value} />
							</Pagination.Item>
						{/if}
					{/each}
					<Pagination.Item>
						<Pagination.Next />
					</Pagination.Item>
				</Pagination.Content>
			{/snippet}
		</Pagination.Root>
	</div>
{/if}
