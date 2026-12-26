package com.musicbox.musicbox

import android.media.audiofx.Equalizer
import com.ryanheise.audioservice.AudioServiceActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import kotlin.math.roundToInt

/**
 * Android audio-effect bridge for the 10-band EQ UI.
 *
 * Safety rules:
 * - NEVER create an Equalizer on audio session 0 (global output mix of all apps,
 *   which also requires privileged permissions and alters other apps' audio).
 * - `setEnabled`/`setGains` are no-ops returning `false` until a non-zero playback
 *   session has been attached and an Equalizer instance exists for it.
 * - `attach` returns a real Boolean availability result (`true` only when the
 *   Equalizer instance exists for the attached non-zero session and exposes at
 *   least one band), so Dart reports runtime `nativeActive` honestly.
 */
class MainActivity : AudioServiceActivity() {
    private var equalizer: Equalizer? = null
    private var attachedSessionId: Int = 0

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "musicbox/equalizer")
            .setMethodCallHandler { call, result ->
                try {
                    when (call.method) {
                        "isAvailable" -> result.success(isEffectAttached())
                        "attach" -> {
                            val sessionId = call.argument<Int>("audioSessionId") ?: 0
                            val gains = call.argument<List<Int>>("gains") ?: emptyList()
                            val enabled = call.argument<Boolean>("enabled") ?: false
                            val ok = attachToSession(sessionId)
                            if (ok) {
                                applyGains(gains)
                                try {
                                    equalizer?.enabled = enabled
                                } catch (_: Exception) {
                                }
                            }
                            result.success(ok && isEffectAttached())
                        }
                        "setEnabled" -> {
                            val enabled = call.argument<Boolean>("enabled") ?: false
                            val eq = activeEqualizer()
                            if (eq == null) {
                                result.success(false)
                            } else {
                                try {
                                    eq.enabled = enabled
                                    result.success(true)
                                } catch (_: Exception) {
                                    result.success(false)
                                }
                            }
                        }
                        "setGains" -> {
                            val gains = call.argument<List<Int>>("gains") ?: emptyList()
                            val ok = activeEqualizer() != null && applyGains(gains)
                            result.success(ok)
                        }
                        "detach" -> {
                            releaseEqualizer()
                            result.success(null)
                        }
                        else -> result.notImplemented()
                    }
                } catch (e: Exception) {
                    result.error("eq_error", e.message, null)
                }
            }
    }

    private fun isEffectAttached(): Boolean {
        val eq = equalizer ?: return false
        if (attachedSessionId <= 0) return false
        return try {
            eq.numberOfBands.toInt() >= 1
        } catch (_: Exception) {
            false
        }
    }

    private fun activeEqualizer(): Equalizer? {
        if (attachedSessionId <= 0) return null
        if (!isEffectAttached()) return null
        return equalizer
    }

    private fun attachToSession(sessionId: Int): Boolean {
        if (sessionId <= 0) {
            releaseEqualizer()
            return false
        }
        if (attachedSessionId == sessionId && equalizer != null) {
            return isEffectAttached()
        }
        releaseEqualizer()
        attachedSessionId = sessionId
        equalizer = try {
            Equalizer(0, sessionId).apply { enabled = false }
        } catch (_: Exception) {
            null
        }
        if (!isEffectAttached()) {
            releaseEqualizer()
            attachedSessionId = 0
            return false
        }
        return true
    }

    private fun applyGains(gains: List<Int>): Boolean {
        val eq = activeEqualizer() ?: return false
        if (gains.isEmpty()) return false
        return try {
            val bands = eq.numberOfBands.toInt()
            if (bands < 1) return false
            val range = eq.bandLevelRange
            val min = range[0].toInt()
            val max = range[1].toInt()
            for (i in 0 until bands) {
                // Map the 10-band UI curve onto however many bands the HAL exposes.
                val pos = (i.toDouble() / (bands - 1).coerceAtLeast(1)) * (gains.size - 1)
                val low = pos.toInt().coerceIn(0, gains.size - 1)
                val high = (low + 1).coerceIn(0, gains.size - 1)
                val frac = pos - low
                val db = gains[low] * (1 - frac) + gains[high] * frac
                val level = (db * 100).roundToInt().coerceIn(min, max).toShort()
                eq.setBandLevel(i.toShort(), level)
            }
            true
        } catch (_: Exception) {
            false
        }
    }

    private fun releaseEqualizer() {
        try {
            equalizer?.release()
        } catch (_: Exception) {
        }
        equalizer = null
        attachedSessionId = 0
    }

    override fun onDestroy() {
        releaseEqualizer()
        super.onDestroy()
    }
}
