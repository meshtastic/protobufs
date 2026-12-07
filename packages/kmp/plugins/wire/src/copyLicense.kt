package org.meshtastic.proto.build

import org.jetbrains.amper.plugins.Input
import org.jetbrains.amper.plugins.Output
import org.jetbrains.amper.plugins.TaskAction
import java.nio.file.Path
import kotlin.io.path.ExperimentalPathApi
import kotlin.io.path.copyTo
import kotlin.io.path.createDirectories
import kotlin.io.path.deleteRecursively

/** Puts the repo's LICENSE at the root of each published module's resources, where the Gradle build put it in every jar. */
@OptIn(ExperimentalPathApi::class)
@TaskAction
fun copyLicense(
    @Input license: Path,
    @Output resourcesDir: Path,
) {
    resourcesDir.deleteRecursively()
    resourcesDir.createDirectories()
    license.copyTo(resourcesDir.resolve("LICENSE"))
}
