package com.bulgaaw.crossaver.util

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.Settings
import androidx.browser.customtabs.CustomTabsIntent
import androidx.core.content.ContextCompat

object StorageHelper {
    fun hasStorageAccess(context: Context): Boolean {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Environment.isExternalStorageManager()
        } else {
            val read = ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.READ_EXTERNAL_STORAGE,
            ) == PackageManager.PERMISSION_GRANTED
            val write = ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.WRITE_EXTERNAL_STORAGE,
            ) == PackageManager.PERMISSION_GRANTED
            read && write
        }
    }

    fun manageAllFilesIntent(context: Context): Intent {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Intent(
                Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                Uri.parse("package:${context.packageName}"),
            )
        } else {
            Intent(
                Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                Uri.parse("package:${context.packageName}"),
            )
        }
    }

    /** A folder picked for an emulator: a file path, or a document tree URI. */
    data class Folder(val path: String, val label: String)

    /**
     * Turns a folder picked with OpenDocumentTree into what crossaver stores. Shared storage
     * becomes a file path when All Files Access is granted, since paths are faster and swap
     * saves with real renames. Anything else, such as the folder Eden or Dolphin shares through
     * its own provider, stays a tree URI with a lasting grant. Queries the provider, so call it
     * off the main thread.
     */
    fun pickedFolder(context: Context, uri: Uri): Folder? {
        if (uri.authority == EXTERNAL_STORAGE && hasStorageAccess(context)) {
            return treeUriToFilePath(uri)?.let { Folder(it, it) }
        }
        val flags = Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
        context.contentResolver.takePersistableUriPermission(uri, flags)
        val label = treeUriToFilePath(uri)?.takeIf { uri.authority == EXTERNAL_STORAGE }
            ?: treeName(context, uri)
            ?: uri.authority.orEmpty()
        return Folder(uri.toString(), label)
    }

    /** Drops the lasting grant for a tree no configured emulator uses any more. */
    fun releaseTree(context: Context, path: String) {
        val uri = Uri.parse(path)
        val flags = Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
        runCatching { context.contentResolver.releasePersistableUriPermission(uri, flags) }
    }

    private fun treeName(context: Context, uri: Uri): String? = runCatching {
        val doc = DocumentsContract.buildDocumentUriUsingTree(uri, DocumentsContract.getTreeDocumentId(uri))
        context.contentResolver.query(doc, arrayOf(DocumentsContract.Document.COLUMN_DISPLAY_NAME), null, null, null)
            ?.use { c -> if (c.moveToFirst()) c.getString(0) else null }
    }.getOrNull()?.takeIf { it.isNotBlank() }

    private const val EXTERNAL_STORAGE = "com.android.externalstorage.documents"

    /**
     * Converts a SAF tree URI returned by OpenDocumentTree (e.g.
     * content://com.android.externalstorage.documents/tree/primary%3AEden)
     * into a direct filesystem path (/storage/emulated/0/Eden) that the Go
     * sync engine can read and stage atomic writes against.
     */
    fun treeUriToFilePath(treeUri: Uri): String? {
        if (!DocumentsContract.isTreeUri(treeUri)) return null
        val docId = DocumentsContract.getTreeDocumentId(treeUri) ?: return null
        val split = docId.split(":", limit = 2)
        if (split.isEmpty()) return null
        val volume = split[0]
        val rel = if (split.size > 1) split[1].trimStart('/') else ""
        val root = when {
            volume.equals("primary", ignoreCase = true) ->
                Environment.getExternalStorageDirectory().absolutePath
            volume.isNotBlank() -> "/storage/$volume"
            else -> return null
        }
        return if (rel.isEmpty()) root else "$root/$rel"
    }

    fun openUrl(context: Context, url: String) {
        val uri = Uri.parse(url)
        try {
            val customTabs = CustomTabsIntent.Builder()
                .setShowTitle(true)
                .build()
            customTabs.launchUrl(context, uri)
        } catch (_: Exception) {
            val fallback = Intent(Intent.ACTION_VIEW, uri)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            context.startActivity(fallback)
        }
    }
}
