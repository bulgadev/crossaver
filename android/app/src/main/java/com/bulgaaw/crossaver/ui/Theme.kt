package com.bulgaaw.crossaver.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

val CrossaverBlue = Color(0xFF1F5FD6)
val CrossaverBlueDark = Color(0xFF6B9EFF)
val CrossaverWarn = Color(0xFFB45309)
val CrossaverWarnContainer = Color(0xFFFEF3C7)
val CrossaverSuccess = Color(0xFF15803D)

private val LightColors = lightColorScheme(
    primary = CrossaverBlue,
    onPrimary = Color.White,
    primaryContainer = Color(0xFFDCE7FF),
    onPrimaryContainer = Color(0xFF0A2459),
    secondary = Color(0xFF4B5563),
    background = Color(0xFFF8FAFC),
    surface = Color.White,
    surfaceVariant = Color(0xFFF1F5F9),
    outline = Color(0xFFCBD5E1),
)

private val DarkColors = darkColorScheme(
    primary = CrossaverBlueDark,
    onPrimary = Color(0xFF0A2459),
    primaryContainer = Color(0xFF183D8A),
    onPrimaryContainer = Color(0xFFDCE7FF),
    secondary = Color(0xFF94A3B8),
    background = Color(0xFF0F172A),
    surface = Color(0xFF1E293B),
    surfaceVariant = Color(0xFF283548),
    outline = Color(0xFF475569),
)

@Composable
fun CrossaverTheme(
    darkTheme: Boolean = isSystemInDarkTheme(),
    content: @Composable () -> Unit,
) {
    MaterialTheme(
        colorScheme = if (darkTheme) DarkColors else LightColors,
        content = content,
    )
}
