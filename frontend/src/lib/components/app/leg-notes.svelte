<script lang="ts">
	import { untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { api } from '#lib/api/client.js';
	import FormError from '#lib/components/app/form-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { t } from '#lib/i18n/index.svelte.js';
	import type { Transaction } from '#lib/ledger/data.js';
	import { request } from '#lib/ledger/request.js';
	import { parseTags } from '#lib/ledger/tags.js';

	/** The note and the tags of one leg of a Transfer: all that can change on it. The other leg keeps its own. */
	let { leg, onsaved }: { leg: Transaction; onsaved: () => void } = $props();

	// the form starts from the leg once; the page makes another one for another leg
	const start = untrack(() => ({ note: leg.note, tags: leg.tags.join(', ') }));
	let note = $state(start.note);
	let tags = $state(start.tags);
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		const res = await request(
			api.PUT('/transactions/{transactionId}', {
				params: { path: { transactionId: leg.id } },
				body: {
					accountId: leg.accountId,
					amount: leg.amount,
					date: leg.date,
					description: leg.description,
					shared: leg.shared,
					...(leg.householdId ? { householdId: leg.householdId } : {}),
					note,
					tags: parseTags(tags)
				}
			})
		);
		busy = false;
		error = res.ok ? '' : res.message;
		if (!res.ok) return;
		toast.success(t('tx.saved'));
		onsaved();
	}
</script>

<form class="flex flex-col gap-4" onsubmit={submit}>
	<FormError message={error} />
	<div class="grid gap-2">
		<Label for="leg-note">{t('tx.field.note')}</Label>
		<textarea
			id="leg-note"
			class="min-h-20 rounded-md border border-input bg-transparent px-2.5 py-2 text-sm shadow-xs outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30"
			maxlength={2000}
			bind:value={note}></textarea>
	</div>
	<div class="grid gap-2">
		<Label for="leg-tags">{t('tx.field.tags')}</Label>
		<Input
			id="leg-tags"
			maxlength={500}
			autocomplete="off"
			placeholder={t('tx.field.tagsHint')}
			bind:value={tags}
		/>
	</div>
	<Button type="submit" class="self-start" disabled={busy}>{t('common.save')}</Button>
</form>
