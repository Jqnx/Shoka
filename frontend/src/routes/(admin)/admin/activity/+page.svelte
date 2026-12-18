<script lang="ts">
	import { Button } from '$lib/components/ui/button/index.js';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import * as Field from '$lib/components/ui/field/index.js';
	import * as Select from '$lib/components/ui/select/index.js';
	import { CircleAlert, Info, TriangleAlert } from '@lucide/svelte';
	import {
		ACTIVITY_CATEGORIES,
		ACTIVITY_CATEGORY_LABELS,
		ACTIVITY_RANGES,
		ACTIVITY_RANGE_LABELS,
		ACTIVITY_SEVERITIES,
		ACTIVITY_SEVERITY_LABELS,
		type ActivitySeverity
	} from '$lib/activity';
	import { cn } from '$lib/utils.js';

	let { data } = $props();

	const filters = $derived(data.filters);
	const lastPage = $derived(
		Math.max(1, Math.ceil(data.activity.total / Math.max(1, data.activity.limit)))
	);

	const categoryOptions = [
		{ value: 'all', label: 'All categories' },
		...ACTIVITY_CATEGORIES.map((category) => ({
			value: category,
			label: ACTIVITY_CATEGORY_LABELS[category]
		}))
	];
	const severityOptions = [
		{ value: 'all', label: 'All severities' },
		...ACTIVITY_SEVERITIES.map((severity) => ({
			value: severity,
			label: ACTIVITY_SEVERITY_LABELS[severity]
		}))
	];
	const rangeOptions = ACTIVITY_RANGES.map((range) => ({
		value: range,
		label: ACTIVITY_RANGE_LABELS[range]
	}));

	// Writable deriveds stay in sync when the server load changes the filters,
	// while binding to the Select updates them until Apply submits the form.
	let category: string = $derived(filters.category ?? 'all');
	let severity: string = $derived(filters.severity ?? 'all');
	let range: string = $derived(filters.range);

	const categoryLabel = $derived(
		categoryOptions.find((option) => option.value === category)?.label
	);
	const severityLabel = $derived(
		severityOptions.find((option) => option.value === severity)?.label
	);
	const rangeLabel = $derived(rangeOptions.find((option) => option.value === range)?.label);

	function severityClass(severity: ActivitySeverity) {
		if (severity === 'error') return 'text-destructive';
		if (severity === 'warning') return 'text-amber-500';
		return 'text-muted-foreground';
	}

	function pageHref(target: number) {
		const params = new URLSearchParams();
		if (filters.category) params.set('category', filters.category);
		if (filters.severity) params.set('severity', filters.severity);
		if (filters.range !== 'all') params.set('range', filters.range);
		if (target > 1) params.set('page', String(target));

		const query = params.toString();
		return query ? `/admin/activity?${query}` : '/admin/activity';
	}
</script>

{#snippet severityIcon(severity: ActivitySeverity)}
	{#if severity === 'error'}
		<CircleAlert class="size-4" />
	{:else if severity === 'warning'}
		<TriangleAlert class="size-4" />
	{:else}
		<Info class="size-4" />
	{/if}
{/snippet}

<svelte:head>
	<title>Activity | Shoka Admin</title>
</svelte:head>

<div class="p-4 sm:p-6">
	<h1 class="text-2xl font-bold tracking-tight">Activity</h1>
	<p class="mt-1 text-sm text-muted-foreground">
		Chronological record of administrative actions, authentication, library changes, and system
		events.
	</p>

	<form method="GET" action="/admin/activity" class="mt-6">
		<Field.FieldGroup class="flex-row flex-wrap items-end gap-3">
			<Field.Field class="w-auto">
				<Select.Root type="single" name="category" bind:value={category}>
					<Select.Trigger id="activity-category" class="w-[170px]" aria-label="Category">
						{categoryLabel}
					</Select.Trigger>
					<Select.Content>
						<Select.Group>
							{#each categoryOptions as option (option.value)}
								<Select.Item value={option.value} label={option.label}>
									{option.label}
								</Select.Item>
							{/each}
						</Select.Group>
					</Select.Content>
				</Select.Root>
			</Field.Field>

			<Field.Field class="w-auto">
				<Select.Root type="single" name="severity" bind:value={severity}>
					<Select.Trigger id="activity-severity" class="w-[150px]" aria-label="Severity">
						{severityLabel}
					</Select.Trigger>
					<Select.Content>
						<Select.Group>
							{#each severityOptions as option (option.value)}
								<Select.Item value={option.value} label={option.label}>
									{option.label}
								</Select.Item>
							{/each}
						</Select.Group>
					</Select.Content>
				</Select.Root>
			</Field.Field>

			<Field.Field class="w-auto">
				<Select.Root type="single" name="range" bind:value={range}>
					<Select.Trigger id="activity-range" class="w-[150px]" aria-label="Time range">
						{rangeLabel}
					</Select.Trigger>
					<Select.Content>
						<Select.Group>
							{#each rangeOptions as option (option.value)}
								<Select.Item value={option.value} label={option.label}>
									{option.label}
								</Select.Item>
							{/each}
						</Select.Group>
					</Select.Content>
				</Select.Root>
			</Field.Field>

			<Button type="submit">Apply</Button>
		</Field.FieldGroup>
	</form>

	{#if data.activity.entries.length === 0}
		<p
			class="mt-6 rounded-xl border border-dashed border-border p-8 text-center text-sm text-muted-foreground"
		>
			No activity recorded for these filters.
		</p>
	{:else}
		<div class="mt-6 overflow-x-auto rounded-xl border border-border">
			<table class="w-full text-left text-sm">
				<thead class="border-b border-border bg-muted/40 text-xs text-muted-foreground">
					<tr>
						<th class="w-10 px-4 py-2.5 font-medium">Severity</th>
						<th class="px-4 py-2.5 font-medium whitespace-nowrap">Time</th>
						<th class="px-4 py-2.5 font-medium whitespace-nowrap">User</th>
						<th class="px-4 py-2.5 font-medium">Event</th>
					</tr>
				</thead>
				<tbody class="divide-y divide-border">
					{#each data.activity.entries as entry (entry.id)}
						<tr class="align-top">
							<td class="px-4 py-3">
								<span
									role="img"
									class={cn('inline-flex', severityClass(entry.severity))}
									aria-label={ACTIVITY_SEVERITY_LABELS[entry.severity]}
									title={ACTIVITY_SEVERITY_LABELS[entry.severity]}
								>
									{@render severityIcon(entry.severity)}
								</span>
							</td>
							<td class="px-4 py-3 text-xs whitespace-nowrap text-muted-foreground tabular-nums">
								<time datetime={entry.created_at}
									>{new Date(entry.created_at).toLocaleString()}</time
								>
							</td>
							<td class="px-4 py-3 font-medium whitespace-nowrap">
								{entry.actor_name || 'System'}
							</td>
							<td class="px-4 py-3">
								<div class="flex flex-wrap items-center gap-2">
									<Badge variant="outline" class="shrink-0 text-[10px]">
										{ACTIVITY_CATEGORY_LABELS[entry.category]}
									</Badge>
									<span class="min-w-0 break-words">{entry.message}</span>
								</div>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		<div class="mt-4 flex items-center justify-between text-sm">
			<Button variant="outline" size="sm" href={pageHref(data.page - 1)} disabled={data.page <= 1}>
				Previous
			</Button>
			<span class="text-muted-foreground">
				Page {data.page} of {lastPage} · {data.activity.total}
				{data.activity.total === 1 ? 'entry' : 'entries'}
			</span>
			<Button
				variant="outline"
				size="sm"
				href={pageHref(data.page + 1)}
				disabled={data.page >= lastPage}
			>
				Next
			</Button>
		</div>
	{/if}
</div>
