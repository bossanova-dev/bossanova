// The App Store pictures: which, in what order, with what words, at which sizes. compose.mjs draws
// them and check.mjs proves them.
//
// The look is the website's (services/marketing/DESIGN.md): flat colours, Inter Display, large
// plain headlines, no gradients. One light ground runs through the whole set.
//
// Store rules for the words: no prices, no "best" or "#1", no quotes from users, no other
// company's name or logo in a headline (App Store Review Guidelines 2.3.7 and 5.2.1).

/** The set's colours. `waves` are the two deeper tones that run on behind every picture. */
export const look = { ground: '#eef5ff', waves: ['#cfe2ff', '#a6caff'], text: '#19171c', line: '#1a6fe6', stop: '#ffffff' }
const questionCard = { x: 0.022, y: 0.5765, w: 0.956, h: 0.316, scale: 1.13, radius: 0.066 }

// A dotted line joins the pictures, and `step` is the stop each one marks. The first three also show
// in search results.
// `zoom` lifts a real crop of the capture off the screen, so its words read at search size:
// x, y, w and h are fractions of the capture, `scale` is its size against the device's own.
export const shots = [
  { id: 'answer', step: 'Answered', capture: 'question', headline: 'Answer your agents anywhere', zoom: questionCard },
  {
    id: 'merge',
    step: 'Merged',
    capture: 'review',
    headline: 'Merge with confidence',
    zoom: { x: 0.036, y: 0.368, w: 0.928, h: 0.3545, scale: 1.15, radius: 0.013 },
  },
  { id: 'list', step: 'Next', capture: 'list', headline: 'See what needs you next' },
  { id: 'start', step: 'Started', capture: 'new', headline: 'Start work from anywhere' },
  { id: 'terminal', step: 'Working', capture: 'terminal-dark', headline: 'Open the live terminal' },
  { id: 'schedules', step: 'Repeating', capture: 'schedules', headline: 'Schedule the routine work' },
  { id: 'watch', step: 'On your wrist', capture: 'watch-question', device: 'watch', headline: 'Answer from your Apple Watch' },
  { id: 'markup', step: 'Sent back', capture: 'markup', headline: 'Draw on it and send it back' },
]

// Apple scales the largest set down for other iPhones; its page also asks for the 6.3-inch size.
export const targets = [
  { id: 'iphone-6.9', width: 1320, height: 2868, appleGroup: 'IPHONE_DYNAMIC_ISLAND_LARGE_PROFILE' },
  { id: 'iphone-6.3', width: 1206, height: 2622, appleGroup: 'IPHONE_DYNAMIC_ISLAND_MEDIUM_PROFILE' },
]

// Shown from iOS 27 on. `safe` is Apple's art safe area; nothing that matters may leave it.
export const creatives = [
  {
    id: 'header',
    appleType: 'PRODUCT_PAGE_HEADER_ASSET',
    width: 3840,
    height: 1646,
    safe: { x: 1097, y: 493, w: 1646, h: 661 },
    headline: 'Answer your agents anywhere',
  },
  {
    id: 'search',
    appleType: 'APP_STORE_SEARCH_RESULTS_ASSET',
    width: 3840,
    height: 2560,
    safe: { x: 836, y: 765, w: 2168, h: 1030 },
    headline: 'Answer your agents anywhere',
    zoom: questionCard,
  },
]

export const watchShots = ['question', 'reply-question', 'permission', 'list', 'merge']
export const watchTarget = { width: 422, height: 514 }
