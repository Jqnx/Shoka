import { eq, sql } from 'drizzle-orm';
import { db } from '$lib/server/db';
import { user as userTable } from '$lib/server/db/auth.schema';
import {
	ACTIVITY_CATEGORIES,
	type ActivityCategory,
	type ActivityEventType,
	type ActivitySeverity
} from '$lib/activity';

type ActivityInput = {
	type: ActivityEventType;
	severity: ActivitySeverity;
	message: string;
	userId?: string | null;
	actorName?: string;
};

export async function recordActivity(input: ActivityInput): Promise<void> {
	try {
		const category = input.type.split('.')[0] as ActivityCategory;
		if (!(ACTIVITY_CATEGORIES as readonly string[]).includes(category)) {
			console.error('Refusing to record activity with unknown category', input.type);
			return;
		}

		await db.run(sql`
			INSERT INTO activity_log (severity, category, event_type, message, user_id, actor_name)
			VALUES (${input.severity}, ${category}, ${input.type}, ${input.message}, ${input.userId ?? null}, ${input.actorName ?? ''})
		`);
	} catch (error) {
		console.error('Failed to record activity', input.type, error);
	}
}

export function activityActor(user: {
	id: string;
	name?: string | null;
	username?: string | null;
	email?: string | null;
}): { userId: string; actorName: string } {
	return {
		userId: user.id,
		actorName: user.name || user.username || user.email || user.id
	};
}

export async function activityUserLabel(userId: string): Promise<string> {
	try {
		const [row] = await db
			.select({
				name: userTable.name,
				username: userTable.username,
				email: userTable.email
			})
			.from(userTable)
			.where(eq(userTable.id, userId))
			.limit(1);

		return row?.name || row?.username || row?.email || userId;
	} catch (error) {
		console.error('Failed to resolve activity user label', userId, error);
		return userId;
	}
}
