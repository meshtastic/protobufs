// SPDX-License-Identifier: GPL-3.0-or-later
package org.meshtastic.toolchain.abi

import org.jetbrains.amper.plugins.ExecutionAvoidance
import org.jetbrains.amper.plugins.Input
import org.jetbrains.amper.plugins.Output
import org.jetbrains.amper.plugins.TaskAction
import org.jetbrains.kotlin.abi.tools.AbiFilters
import org.jetbrains.kotlin.abi.tools.AbiTools
import org.jetbrains.kotlin.abi.tools.KlibTarget
import java.nio.file.Path
import kotlin.io.path.copyTo
import kotlin.io.path.createDirectories
import kotlin.io.path.deleteIfExists
import kotlin.io.path.deleteRecursively
import kotlin.io.path.exists
import kotlin.io.path.isDirectory
import kotlin.io.path.isRegularFile
import kotlin.io.path.listDirectoryEntries
import kotlin.io.path.name
import kotlin.io.path.readText
import kotlin.io.path.useLines
import kotlin.io.path.writeText

private val tools: AbiTools by lazy { AbiTools.getInstance(AbiTools::class.java.classLoader) }

private const val TARGETS_PREFIX = "// Targets: ["
private const val ALIAS_PREFIX = "// Alias: "

/** The targets a committed klib dump covers, from its `// Targets: [a, b]` header; empty when there is no dump. */
internal fun baselineTargets(klibDump: Path): Set<String> {
    if (!klibDump.exists()) return emptySet()
    val header = klibDump.useLines { lines -> lines.firstOrNull { it.startsWith(TARGETS_PREFIX) } } ?: return emptySet()
    return header.removePrefix(TARGETS_PREFIX).substringBefore(']').split(',').map { it.trim() }.filter { it.isNotEmpty() }
        .toSet()
}

private fun apiDir(settings: Settings, moduleDir: String): Path = Path.of(moduleDir).resolve(settings.apiDir).normalize()

/**
 * Plugin references expose no Android or klib artifacts, so this reads the Toolchain's task directories. The Toolchain
 * builds Apple targets only on a Mac and skips them silently elsewhere, so a build that lacks a target the committed
 * klib dump covers is refused rather than dumped as if that target's API were removed.
 */
@TaskAction(executionAvoidance = ExecutionAvoidance.Disabled)
fun dumpAbi(
    settings: Settings,
    @Input(inferTaskDependency = false) buildTasksDir: Path,
    moduleName: String,
    moduleDir: String,
    @Output outDir: Path,
) {
    if (outDir.exists()) outDir.deleteRecursively()
    outDir.createDirectories()
    val filters = AbiFilters(emptySet(), settings.excludedNames.toSet(), emptySet(), settings.excludedAnnotations.toSet())

    fun jar(task: String): Path? {
        val dir = buildTasksDir.resolve("_${moduleName}_$task").takeIf { it.isDirectory() } ?: return null
        val jars = dir.listDirectoryEntries("*.jar")
        check(jars.size <= 1) { "expected one jar in ${dir.fileName}, found ${jars.joinToString { it.name }}" }
        return jars.singleOrNull()
    }

    fun dumpJvm(jarFile: Path, to: Path) {
        to.parent.createDirectories()
        to.writeText(StringBuilder().also { tools.printJvmDump(it, listOf(jarFile.toFile()), filters) }.toString())
    }
    val jvm = jar("jarJvm")
    val android = jar("jarAndroidDebug")
    if (jvm != null) dumpJvm(jvm, outDir.resolve(if (android != null) "jvm/$moduleName.api" else "$moduleName.api"))
    if (android != null) dumpJvm(android, outDir.resolve("android/$moduleName.api"))

    val klibs = klibTargets(buildTasksDir, moduleName)
    val klibName = "$moduleName.klib.api"
    val missing = baselineTargets(apiDir(settings, moduleDir).resolve(klibName)) - klibs.keys
    check(missing.isEmpty()) {
        "the build has no klib for ${missing.sorted().joinToString()}, which $klibName covers. Run `./kotlin build` on " +
            "macOS first. To drop a target on purpose, run `./kotlin clean` and `./kotlin build` on macOS, so no stale klib " +
            "of it remains, then delete $klibName and run `./kotlin do updateAbi`."
    }
    if (klibs.isNotEmpty()) {
        val merged = tools.createKlibDump()
        klibs.forEach { (name, klib) -> merged.merge(tools.extractKlibAbi(klib.toFile(), KlibTarget(name), filters)) }
        outDir.resolve(klibName).writeText(merged.print(StringBuilder()).toString())
    }
    println("dumped the ABI of $moduleName: ${listOfNotNull(jvm?.let { "jvm" }, android?.let { "android" }).plus(klibs.keys).joinToString()}")
}

/**
 * The module's klibs by target, from `_<module>_compile<Target>Debug` task directories. Directories persist across
 * builds, so a target removed from the module still shows here until `./kotlin clean`.
 */
internal fun klibTargets(buildTasksDir: Path, moduleName: String): Map<String, Path> {
    if (!buildTasksDir.isDirectory()) return emptyMap()
    val prefix = "_${moduleName}_compile"
    return buildTasksDir.listDirectoryEntries().asSequence()
        .filter { it.isDirectory() && it.name.startsWith(prefix) }
        .mapNotNull { dir ->
            // Strip the module's prefix first, so a module whose name contains "Test" or ends in "Release" still matches.
            // Native targets have Debug and Release variants; web targets have one, unsuffixed.
            val variant = dir.name.removePrefix(prefix)
            if (variant.endsWith("Release")) return@mapNotNull null
            val target = variant.removeSuffix("Debug").replaceFirstChar(Char::lowercase)
            if (target.isEmpty() || target.endsWith("Test") || target in setOf("jvm", "android") || target.startsWith("metadata")) {
                return@mapNotNull null
            }
            dir.resolve("$moduleName.klib").takeIf { it.exists() }?.let { target to it }
        }
        .sortedBy { it.first }
        .toMap()
}

/** The dump files one module owns, relative to the api directory; modules may share an api directory. */
private fun ownedDumps(moduleName: String) =
    listOf("$moduleName.api", "jvm/$moduleName.api", "android/$moduleName.api", "$moduleName.klib.api")

private fun dumps(root: Path, moduleName: String): Map<String, Path> =
    ownedDumps(moduleName).associateWith { root.resolve(it) }.filterValues { it.isRegularFile() }

/**
 * Fails when a built dump differs from the committed one, when a committed dump has no built counterpart, or when
 * built surface has no committed dump. With [Settings.additionsAllowed], a dump may gain declarations or targets.
 */
@TaskAction(executionAvoidance = ExecutionAvoidance.Disabled)
fun checkAbi(settings: Settings, moduleName: String, @Input builtDir: Path, moduleDir: String) {
    val built = dumps(builtDir, moduleName)
    val baseline = dumps(apiDir(settings, moduleDir), moduleName)
    // A published module always has surface, so an empty check is a module nothing was built for.
    check(built.isNotEmpty() || baseline.isNotEmpty()) { "nothing was built for this module: run `./kotlin build` first" }
    val problems = (built.keys + baseline.keys).sorted().mapNotNull { name ->
        val b = built[name]
        val c = baseline[name]
        when {
            b == null -> "$name is committed but was not built: run `./kotlin build` first, on a Mac for Apple targets"
            c == null -> "$name was built but is not committed"
            settings.additionsAllowed -> removedDeclarations(c.readText(), b.readText())
                .takeIf { it.isNotEmpty() }
                ?.joinToString("\n", "declarations $name has that the build no longer does:\n") { "  $it" }
            b.readText() != c.readText() -> "ABI changed in $name:\n" + tools.filesDiff(c.toFile(), b.toFile())
            else -> null
        }
    }
    check(problems.isEmpty()) { problems.joinToString("\n") + "\nrun `./kotlin do updateAbi` if the change is intended" }
    println("ABI matches ${baseline.size} committed dump(s)" + if (settings.additionsAllowed) ", additions allowed" else "")
}

private fun targetsOf(comment: String): Set<String> =
    comment.substringAfter('[').substringBefore(']').split(',').map { it.trim() }.filter { it.isNotEmpty() }.toSet()

/**
 * A dump's declarations, each keyed with its enclosing declarations (found by indentation) and mapped to the targets
 * it exists on. A merged klib dump marks a declaration missing from some targets with a `// Targets: [...]` line just
 * above it; an unmarked one inherits its parent's targets, and at the top the dump header's. A JVM dump has none.
 * Such a line may name a group the header defines (`// Alias: ios => [iosArm64, iosX64]`), which is expanded here, so
 * a declaration is compared by the targets it is on, however the dump groups them.
 */
internal fun declarations(dump: String): Map<String, Set<String>> {
    // The first `// Targets:` line is the header; any later one marks the declaration after it.
    var header: Set<String>? = null
    var pending: Set<String>? = null
    val aliases = HashMap<String, Set<String>>()
    fun expanded(targets: Set<String>) = targets.flatMapTo(LinkedHashSet()) { aliases[it] ?: setOf(it) }
    val path = ArrayDeque<Triple<Int, String, Set<String>>>()
    val result = LinkedHashMap<String, Set<String>>()
    for (line in dump.lineSequence()) {
        if (line.isBlank()) continue
        val trimmed = line.trim()
        if (trimmed.startsWith("//")) {
            if (trimmed.startsWith(TARGETS_PREFIX)) {
                if (header == null) header = targetsOf(trimmed) else pending = expanded(targetsOf(trimmed))
            } else if (trimmed.startsWith(ALIAS_PREFIX)) {
                aliases[trimmed.removePrefix(ALIAS_PREFIX).substringBefore("=>").trim()] = expanded(targetsOf(trimmed))
            }
            continue
        }
        val indent = line.length - line.trimStart().length
        while (path.isNotEmpty() && path.last().first >= indent) path.removeLast()
        val targets = pending ?: path.lastOrNull()?.third ?: header.orEmpty()
        pending = null
        val key = (path.map { it.second } + trimmed).joinToString(" > ")
        path.addLast(Triple(indent, trimmed, targets))
        result[key] = targets
    }
    return result
}

/** Declarations of [baseline] that [built] lacks, or lacks on some of the baseline's targets. */
internal fun removedDeclarations(baseline: String, built: String): List<String> {
    val now = declarations(built)
    return declarations(baseline).mapNotNull { (key, targets) ->
        val builtTargets = now[key] ?: return@mapNotNull key
        val gone = targets - builtTargets
        if (gone.isEmpty()) null else "$key (gone on ${gone.sorted().joinToString()})"
    }
}

/** Writes this module's built dumps into the api directory and removes its dumps that no longer exist. */
@TaskAction(executionAvoidance = ExecutionAvoidance.Disabled)
fun updateAbi(settings: Settings, moduleName: String, @Input builtDir: Path, moduleDir: String) {
    val apiDir = apiDir(settings, moduleDir)
    val built = dumps(builtDir, moduleName)
    // An empty dump means nothing was built, not that the module has no API: keep the committed baselines.
    check(built.isNotEmpty()) { "no ABI was dumped for $moduleName: run `./kotlin build` first" }
    ownedDumps(moduleName).filter { it !in built }.forEach { apiDir.resolve(it).deleteIfExists() }
    built.forEach { (name, file) ->
        val target = apiDir.resolve(name)
        target.parent.createDirectories()
        file.copyTo(target, overwrite = true)
    }
    println("wrote ${built.keys.joinToString { "${apiDir.fileName}/$it" }}")
}
