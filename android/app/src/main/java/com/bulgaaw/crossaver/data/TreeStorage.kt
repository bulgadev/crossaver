package com.bulgaaw.crossaver.data

import android.content.ContentResolver
import android.content.Context
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import com.bulgaaw.crossaver.core.mobile.Storage
import org.json.JSONArray
import org.json.JSONObject
import java.io.FileNotFoundException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong

/**
 * The Go core's [Storage] on top of the Storage Access Framework. It serves emulator folders
 * picked as document trees, including the ones Eden and Dolphin share through their own
 * DocumentsProviders, which no file path can reach.
 *
 * Paths are slash-separated and relative to the tree. Document ids are found by listing each
 * folder on the way and are cached, since a provider may use ids that aren't paths.
 */
class TreeStorage(context: Context) : Storage {
    private val resolver: ContentResolver = context.applicationContext.contentResolver
    private val ids = ConcurrentHashMap<String, String>()
    private val handles = ConcurrentHashMap<Long, Handle>()
    private val nextHandle = AtomicLong()

    private class Handle(
        val pfd: ParcelFileDescriptor,
        val input: InputStream? = null,
        val output: OutputStream? = null,
    )

    private class Doc(val id: String, val name: String, val dir: Boolean, val size: Long, val mtime: Long) {
        fun json(): JSONObject = JSONObject()
            .put("name", name)
            .put("dir", dir)
            .put("size", size)
            .put("mtime", mtime)
    }

    override fun stat(tree: String, path: String): String = guard {
        onDoc(tree, path) { id -> query(tree, id) ?: throw notFound() }.json().toString()
    }

    override fun list(tree: String, path: String): String = guard {
        val arr = JSONArray()
        onDoc(tree, path) { id -> children(tree, path, id) }.forEach { arr.put(it.json()) }
        arr.toString()
    }

    override fun openRead(tree: String, path: String): Long = guard {
        val pfd = onDoc(tree, path) { id -> open(tree, id, "r") }
        register(Handle(pfd, input = ParcelFileDescriptor.AutoCloseInputStream(pfd)))
    }

    override fun read(handle: Long, max: Long): ByteArray = guard {
        val input = handle(handle).input ?: throw IOException("not open for reading")
        val buf = ByteArray(max.toInt())
        val n = input.read(buf)
        if (n <= 0) ByteArray(0) else buf.copyOf(n)
    }

    override fun create(tree: String, path: String): Long = guard {
        val pfd = ifExists { onDoc(tree, path) { open(tree, it, "wt") } }
            ?: open(tree, makeDocument(tree, path, MIME_FILE), "wt")
        register(Handle(pfd, output = ParcelFileDescriptor.AutoCloseOutputStream(pfd)))
    }

    override fun write(handle: Long, data: ByteArray) = guard {
        val output = handle(handle).output ?: throw IOException("not open for writing")
        output.write(data)
    }

    override fun sync(handle: Long) = guard {
        val h = handle(handle)
        h.output?.flush()
        h.pfd.fileDescriptor.sync()
    }

    override fun close(handle: Long) = guard {
        val h = handles.remove(handle) ?: return@guard
        // Each stream closes its descriptor.
        (h.input ?: h.output)?.close()
    }

    override fun mkdir(tree: String, path: String) = guard {
        makeDocument(tree, path, Document.MIME_TYPE_DIR)
        Unit
    }

    override fun delete(tree: String, path: String) = guard {
        onDoc(tree, path) { id -> deleteTree(tree, path, id) }
    }

    override fun rename(tree: String, path: String, newName: String) = guard {
        val target = sibling(path, newName)
        onDoc(tree, path) { id ->
            // SAF can't rename onto an existing name, so clear it first.
            ifExists { onDoc(tree, target) { deleteTree(tree, target, it) } }
            val result = runCatching {
                DocumentsContract.renameDocument(resolver, docUri(tree, id), newName)
            }
            forget(tree, path)
            // A null result with no error means the id didn't change.
            val newId = result.getOrNull()?.let(DocumentsContract::getDocumentId)
                ?: id.takeIf { result.isSuccess }
            val renamed = newId?.let { query(tree, it) }
            if (renamed == null) {
                // The provider can't rename: copy, then delete the original.
                copyTree(tree, id, target)
                deleteTree(tree, path, id)
                return@onDoc
            }
            if (renamed.name != newName) {
                throw IOException("the emulator's storage renamed $newName to ${renamed.name}")
            }
            ids[key(tree, target)] = renamed.id
        }
    }

    private fun copyTree(tree: String, fromId: String, to: String) {
        val from = query(tree, fromId) ?: throw notFound()
        if (from.dir) {
            makeDocument(tree, to, Document.MIME_TYPE_DIR)
            children(tree, null, fromId).forEach { copyTree(tree, it.id, "$to/${it.name}") }
            return
        }
        val toId = makeDocument(tree, to, MIME_FILE)
        resolver.openInputStream(docUri(tree, fromId))!!.use { input ->
            resolver.openOutputStream(docUri(tree, toId), "wt")!!.use { input.copyTo(it) }
        }
    }

    /** Deletes depth-first: some providers only delete empty folders. */
    private fun deleteTree(tree: String, path: String, id: String) {
        val doc = query(tree, id) ?: throw notFound()
        if (doc.dir) {
            children(tree, path, id).forEach { deleteTree(tree, "$path/${it.name}", it.id) }
        }
        if (!DocumentsContract.deleteDocument(resolver, docUri(tree, id))) {
            throw IOException("couldn't delete ${doc.name}")
        }
        forget(tree, path)
    }

    private fun makeDocument(tree: String, path: String, mime: String): String {
        val name = path.substringAfterLast('/')
        val parent = resolve(tree, parentOf(path))
        val uri = DocumentsContract.createDocument(resolver, docUri(tree, parent), mime, name)
            ?: throw IOException("couldn't create $name")
        val id = DocumentsContract.getDocumentId(uri)
        val made = query(tree, id)
        if (made?.name != name) {
            DocumentsContract.deleteDocument(resolver, uri)
            throw IOException("the emulator's storage named $name ${made?.name}")
        }
        ids[key(tree, path)] = id
        return id
    }

    /**
     * Runs [block] on the document at [path]. A cached id that went stale (the emulator
     * deleted or renamed the file since) is looked up again once.
     */
    private fun <T> onDoc(tree: String, path: String, block: (String) -> T): T {
        val cached = ids.containsKey(key(tree, path))
        val id = resolve(tree, path)
        try {
            return block(id)
        } catch (e: FileNotFoundException) {
            if (!cached) throw e
        }
        forget(tree, path)
        return block(resolve(tree, path))
    }

    private fun resolve(tree: String, path: String): String {
        if (path.isEmpty()) return DocumentsContract.getTreeDocumentId(Uri.parse(tree))
        ids[key(tree, path)]?.let { return it }
        val parentPath = parentOf(path)
        val parent = resolve(tree, parentPath)
        children(tree, parentPath, parent)
        return ids[key(tree, path)] ?: throw notFound()
    }

    /** Lists a folder. With [path] set, caches the children's ids. */
    private fun children(tree: String, path: String?, id: String): List<Doc> {
        val uri = DocumentsContract.buildChildDocumentsUriUsingTree(Uri.parse(tree), id)
        val out = mutableListOf<Doc>()
        resolver.query(uri, PROJECTION, null, null, null)?.use { c ->
            while (c.moveToNext()) out += doc(c)
        } ?: throw notFound()
        if (path != null) {
            out.forEach { ids[key(tree, if (path.isEmpty()) it.name else "$path/${it.name}")] = it.id }
        }
        return out
    }

    private fun query(tree: String, id: String): Doc? =
        resolver.query(docUri(tree, id), PROJECTION, null, null, null)?.use { c ->
            if (c.moveToFirst()) doc(c) else null
        }

    private fun doc(c: android.database.Cursor) = Doc(
        id = c.getString(0),
        name = c.getString(1) ?: "",
        dir = c.getString(2) == Document.MIME_TYPE_DIR,
        size = if (c.isNull(3)) 0 else c.getLong(3),
        mtime = if (c.isNull(4)) 0 else c.getLong(4),
    )

    private fun open(tree: String, id: String, mode: String): ParcelFileDescriptor =
        resolver.openFileDescriptor(docUri(tree, id), mode) ?: throw notFound()

    private fun register(h: Handle): Long {
        val n = nextHandle.incrementAndGet()
        handles[n] = h
        return n
    }

    private fun handle(n: Long) = handles[n] ?: throw IOException("file is closed")

    private fun forget(tree: String, path: String) {
        val k = key(tree, path)
        ids.keys.removeIf { it == k || it.startsWith("$k/") }
    }

    private fun docUri(tree: String, id: String) =
        DocumentsContract.buildDocumentUriUsingTree(Uri.parse(tree), id)

    private fun key(tree: String, path: String) = "$tree\u0000$path"

    private fun parentOf(path: String) = path.substringBeforeLast('/', "")

    private fun sibling(path: String, name: String) =
        parentOf(path).let { if (it.isEmpty()) name else "$it/$name" }

    private fun notFound() = FileNotFoundException(NOT_FOUND)

    /** Runs [block], or returns null if what it works on doesn't exist. */
    private inline fun <T> ifExists(block: () -> T): T? = try {
        block()
    } catch (e: FileNotFoundException) {
        if (e.message != NOT_FOUND) throw e
        null
    }

    /** Turns a revoked grant into a message the user can act on. */
    private inline fun <T> guard(block: () -> T): T = try {
        block()
    } catch (e: SecurityException) {
        throw IOException("crossaver lost access to this folder. Remove it and add it again.")
    }

    companion object {
        /** The message the Go core reads as "no such file". */
        private const val NOT_FOUND = "ENOENT"
        private const val MIME_FILE = "application/octet-stream"
        private val PROJECTION = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE,
            Document.COLUMN_SIZE,
            Document.COLUMN_LAST_MODIFIED,
        )
    }
}
