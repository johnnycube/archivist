// The names of the categories an event can have (domain.Category).
import { m } from '#lib/paraglide/messages.js';

const NAMES = {
  content: () => m.category_content(),
  message: () => m.category_message(),
  reaction: () => m.category_reaction(),
  save: () => m.category_save(),
  connection: () => m.category_connection(),
  media: () => m.category_media(),
  profile: () => m.category_profile(),
  consumption: () => m.category_consumption(),
  other: () => m.category_other()
};

// A category this page does not know (a newer server) is shown as it is.
export const categoryName = (c) => (Object.hasOwn(NAMES, c) ? NAMES[c]() : c);
