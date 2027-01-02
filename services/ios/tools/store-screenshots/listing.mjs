// The words of the App Store listing. check.mjs holds them to Apple's limits and upload.mjs sends
// them, so change them here and not in App Store Connect.
//
// Apple searches the name, the subtitle and the keywords, each word once, so no word repeats.
// Keywords may not name another company's product (App Store Review Guideline 2.3.7).
export const listing = {
  name: 'Bossanova: AI Coding Agents',
  subtitle: 'Remote control, review, merge',
  keywords: 'developer,code,pull,request,terminal,git,orchestrator,programming,devops,cli,approve,vibe,workflow',
  promotionalText:
    'Your agents keep working on your computer. Answer their questions, check what they made and merge it, from your iPhone or Apple Watch.',
  description: `Your coding agents run on your computer. Bossanova shows you what they need, so you can answer, review and merge from anywhere.

ANSWER
• See every question from every agent in one list, with the ones that need you first
• Tap one of the agent's options, or type or dictate your own answer
• Allow or refuse a command after reading all of it
• Catch up one card at a time

REVIEW
• Read the review page an agent made for its work: what changed, what was tested and how sure it is
• Draw on a screenshot, add numbered notes and send it back
• Merge the pull request when it is ready
• Put an agent on a merge conflict with one tap

START WORK
• Open a new session on any of your computers
• Send a photo or file from another app straight into a chat
• Schedule the routine work, such as dependency updates and flaky tests
• Open the live terminal of any agent

STAY INFORMED
• Notifications show the question, with its answers as buttons
• The app icon and the Lock Screen show when something needs you
• On Apple Watch, answer with a tap or your voice

PRIVATE
Chats and terminals are encrypted between your iPhone and your computers. Only your devices hold the key. Dictation is turned into text on your iPhone.

WHAT YOU NEED
Bossanova on a Mac or Linux computer, signed in to the same account. It is free with one computer and this iPhone. It works with agents such as Claude Code, Codex and Gemini, which you install and sign in to on that computer.`,
  whatsNew: `• Resolve puts an agent on a merge conflict with one tap
• The app icon shows how many sessions need you
• The Lock Screen card appears only when something needs you
• Cards say in plain words what is wrong and what happens next
• Continue a session with another agent
• See stacked pull requests and the order they merge in
• Scroll back through an agent's terminal
• Fewer notifications that need nothing from you`,
}
