package com.example.pguard.presentation.accountability

import kotlin.random.Random

/**
 * Pure-Kotlin generator and anti-paste evaluator for the "Myself" typing commitment challenge.
 *
 * Appends a unique 4-character confirmation code to each randomized phrase so pre-saved
 * clipboard snippets cannot be reused, and blocks bulk paste insertions while allowing
 * normal IME composition, autocorrect, glide typing, and fast keystroke batching.
 */
object TypingChallengeEngine {

    private val PLEDGES = listOf(
        "I choose my long term goals over temporary impulse and take full ownership of this action.",
        "I understand that turning off protection puts my progress at risk and I proceed with awareness.",
        "I am calm, deliberate, and taking full responsibility for changing my digital boundaries today.",
        "Short term urges fade within minutes while discipline builds lasting freedom and focus.",
        "I refuse to trade future clarity and self respect for a moment of mindless distraction.",
        "Every time I pause and reflect before disabling a guard I strengthen my self control.",
        "My attention is valuable and I intentionally protect my mind from impulsive scrolling.",
        "I commit to staying honest with myself and keeping my recovery standards intact today.",
        "Discomfort is temporary growth; breaking a habit requires patience and clear boundaries.",
        "I am stepping back to think clearly instead of reacting automatically to a craving.",
        "True freedom comes from mastering my impulses rather than giving in to convenience.",
        "I take full accountability for this decision and the impact it has on my daily habits."
    )

    private const val CODE_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
    private const val CODE_LENGTH = 4
    private const val MAX_SINGLE_EDIT_INSERTION = 24
    private const val BULK_REPLACE_MIN_REMOVED = 4
    private const val BULK_REPLACE_MIN_INSERTED = 6

    data class TypingInputResult(
        val acceptedText: String,
        val pasteBlocked: Boolean
    )

    data class PrefixMatchState(
        val matchedCount: Int,
        val firstMismatchIndex: Int?,
        val isComplete: Boolean
    )

    fun generateChallenge(random: Random = Random.Default): String {
        val base = PLEDGES[random.nextInt(PLEDGES.size)]
        val code = buildString(CODE_LENGTH) {
            repeat(CODE_LENGTH) {
                append(CODE_ALPHABET[random.nextInt(CODE_ALPHABET.length)])
            }
        }
        return "$base [$code]"
    }

    /**
     * Allows normal typing, fast keystroke batching (including whitespace that arrives with
     * batched input), IME composing/autocorrect, glide/suggestion commits, and deletions while
     * rejecting clipboard paste bursts. When an IME composition is active, word replacements are
     * never treated as a paste because keyboards replace whole composing words on autocorrect.
     */
    fun sanitizeTypedInput(
        previous: String,
        candidate: String,
        hadComposition: Boolean = false
    ): TypingInputResult {
        val normalizedCandidate = normalizeTypedText(candidate)
        if (normalizedCandidate == previous) {
            return TypingInputResult(acceptedText = previous, pasteBlocked = false)
        }

        val minLen = minOf(previous.length, normalizedCandidate.length)
        var prefix = 0
        while (prefix < minLen && previous[prefix] == normalizedCandidate[prefix]) {
            prefix++
        }

        var suffix = 0
        while (
            suffix < (previous.length - prefix) &&
            suffix < (normalizedCandidate.length - prefix) &&
            previous[previous.length - 1 - suffix] == normalizedCandidate[normalizedCandidate.length - 1 - suffix]
        ) {
            suffix++
        }

        val inserted = normalizedCandidate.substring(prefix, normalizedCandidate.length - suffix)
        val removedLen = previous.length - prefix - suffix
        val isBulkReplacement = !hadComposition &&
            removedLen >= BULK_REPLACE_MIN_REMOVED &&
            inserted.length >= BULK_REPLACE_MIN_INSERTED

        if (inserted.length > MAX_SINGLE_EDIT_INSERTION || isBulkReplacement) {
            return TypingInputResult(acceptedText = previous, pasteBlocked = true)
        }
        return TypingInputResult(acceptedText = normalizedCandidate, pasteBlocked = false)
    }

    fun evaluatePrefix(target: String, input: String): PrefixMatchState {
        val normalizedTarget = normalizeTypedText(target)
        val normalizedInput = normalizeTypedText(input)
        val overlap = minOf(normalizedTarget.length, normalizedInput.length)
        for (i in 0 until overlap) {
            if (!normalizedTarget[i].equals(normalizedInput[i], ignoreCase = true)) {
                return PrefixMatchState(
                    matchedCount = i,
                    firstMismatchIndex = i,
                    isComplete = false
                )
            }
        }
        if (normalizedInput.length > normalizedTarget.length) {
            return PrefixMatchState(
                matchedCount = normalizedTarget.length,
                firstMismatchIndex = normalizedTarget.length,
                isComplete = false
            )
        }
        return PrefixMatchState(
            matchedCount = overlap,
            firstMismatchIndex = null,
            isComplete = normalizedInput.length == normalizedTarget.length
        )
    }

    private fun normalizeTypedText(raw: String): String {
        if (raw.none { it == '\u00A0' || it == '\u202F' }) return raw
        return buildString(raw.length) {
            for (ch in raw) {
                append(
                    when (ch) {
                        '\u00A0', '\u202F' -> ' '
                        else -> ch
                    }
                )
            }
        }
    }
}
