package com.bulgaaw.crossaver.sync

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.bulgaaw.crossaver.MainActivity
import com.bulgaaw.crossaver.R
import com.bulgaaw.crossaver.data.AppConfigStore
import com.bulgaaw.crossaver.data.CoreBridge
import com.bulgaaw.crossaver.util.StorageHelper
import java.util.concurrent.TimeUnit

class SyncWorker(
    appContext: Context,
    params: WorkerParameters,
) : CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result {
        val store = AppConfigStore(applicationContext)
        val cfg = store.load()
        if (!cfg.isPaired || cfg.emulators.none { it.enabled }) {
            return Result.success()
        }
        if (!StorageHelper.hasStorageAccess(applicationContext)) {
            return Result.success()
        }

        return try {
            val (report, raw) = CoreBridge.sync(cfg.serverUrl, cfg.token, cfg.emulators)
            store.saveLastReportRaw(raw)

            val notify = inputData.getBoolean(KEY_NOTIFY_ALWAYS, false) ||
                report.pushed > 0 || report.pulled > 0 || report.conflicts > 0 || report.failed > 0 || report.error.isNotBlank()
            if (notify) {
                val (title, body) = when {
                    report.error.isNotBlank() ->
                        "Sync failed" to report.error
                    report.conflicts > 0 ->
                        "Save conflict needs your choice" to "${report.conflicts} game(s) have conflicting saves. Open crossaver to choose which to keep."
                    report.pushed > 0 || report.pulled > 0 ->
                        "Saves synced" to buildString {
                            val parts = mutableListOf<String>()
                            if (report.pushed > 0) parts += "${report.pushed} pushed"
                            if (report.pulled > 0) parts += "${report.pulled} pulled"
                            if (report.failed > 0) parts += "${report.failed} failed"
                            append(parts.joinToString(", "))
                        }
                    report.failed > 0 ->
                        "Sync finished with errors" to "${report.failed} save(s) failed to sync."
                    else ->
                        "Saves up to date" to "Everything is already in sync."
                }
                showNotification(applicationContext, title, body)
            }
            Result.success()
        } catch (e: Exception) {
            if (inputData.getBoolean(KEY_NOTIFY_ALWAYS, false)) {
                showNotification(applicationContext, "Sync failed", e.message ?: "Could not reach server")
            }
            Result.retry()
        }
    }

    companion object {
        private const val PERIODIC_WORK_NAME = "crossaver_periodic_sync"
        private const val IMMEDIATE_WORK_NAME = "crossaver_immediate_sync"
        private const val CHANNEL_ID = "crossaver_sync"
        private const val NOTIF_ID = 1001
        const val KEY_NOTIFY_ALWAYS = "notify_always"

        fun schedulePeriodic(context: Context, enabled: Boolean, intervalMinutes: Long) {
            val wm = WorkManager.getInstance(context.applicationContext)
            if (!enabled) {
                wm.cancelUniqueWork(PERIODIC_WORK_NAME)
                return
            }
            val constraints = Constraints.Builder()
                .setRequiredNetworkType(NetworkType.CONNECTED)
                .build()
            val req = PeriodicWorkRequestBuilder<SyncWorker>(
                intervalMinutes.coerceAtLeast(15L),
                TimeUnit.MINUTES,
            )
                .setConstraints(constraints)
                .build()
            wm.enqueueUniquePeriodicWork(
                PERIODIC_WORK_NAME,
                ExistingPeriodicWorkPolicy.UPDATE,
                req,
            )
        }

        fun enqueueNow(context: Context, notifyAlways: Boolean = true) {
            val constraints = Constraints.Builder()
                .setRequiredNetworkType(NetworkType.CONNECTED)
                .build()
            val req = OneTimeWorkRequestBuilder<SyncWorker>()
                .setConstraints(constraints)
                .setInputData(androidx.work.workDataOf(KEY_NOTIFY_ALWAYS to notifyAlways))
                .build()
            WorkManager.getInstance(context.applicationContext).enqueueUniqueWork(
                IMMEDIATE_WORK_NAME,
                ExistingWorkPolicy.REPLACE,
                req,
            )
        }

        private fun showNotification(context: Context, title: String, text: String) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
            ) {
                return
            }
            val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            val ch = NotificationChannel(
                CHANNEL_ID,
                "Save Sync",
                NotificationManager.IMPORTANCE_DEFAULT,
            )
            nm.createNotificationChannel(ch)

            val openIntent = Intent(context, MainActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
            val pi = PendingIntent.getActivity(
                context,
                0,
                openIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )

            val notif = NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_sync_tile)
                .setContentTitle(title)
                .setContentText(text)
                .setStyle(NotificationCompat.BigTextStyle().bigText(text))
                .setContentIntent(pi)
                .setAutoCancel(true)
                .build()
            NotificationManagerCompat.from(context).notify(NOTIF_ID, notif)
        }
    }
}
