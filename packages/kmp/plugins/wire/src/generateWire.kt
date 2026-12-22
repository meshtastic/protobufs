package org.meshtastic.proto.build

import com.squareup.wire.WireLogger
import com.squareup.wire.kotlin.OneofMode
import com.squareup.wire.schema.CustomTarget
import com.squareup.wire.schema.KotlinTarget
import com.squareup.wire.schema.Location
import com.squareup.wire.schema.Target
import com.squareup.wire.schema.WireRun
import okio.FileSystem
import org.jetbrains.amper.plugins.Input
import org.jetbrains.amper.plugins.Output
import org.jetbrains.amper.plugins.TaskAction
import java.nio.file.Path
import kotlin.io.path.ExperimentalPathApi
import kotlin.io.path.copyTo
import kotlin.io.path.copyToRecursively
import kotlin.io.path.createDirectories
import kotlin.io.path.deleteRecursively
import kotlin.io.path.pathString

/**
 * Runs the Wire compiler over the repo's protos: the models and field-metadata registry for the
 * `protobufs` module, the kotlinx.serialization serializers for `serialization`.
 */
@OptIn(ExperimentalPathApi::class)
@TaskAction
fun generateWire(
    settings: Settings,
    @Input protoDir: Path,
    @Input nanopbProto: Path,
    @Output protoWorkDir: Path,
    @Output kotlinOut: Path,
    @Output metadataOut: Path,
    @Output serializersOut: Path,
) {
    listOf(protoWorkDir, kotlinOut, metadataOut, serializersOut).forEach {
        it.deleteRecursively()
        it.createDirectories()
    }
    // Wire's source path is the whole directory, so hand it a copy holding only the protos it should see.
    protoDir.copyToRecursively(protoWorkDir.resolve("meshtastic"), followLinks = false, overwrite = true)
    nanopbProto.copyTo(protoWorkDir.resolve("nanopb.proto"))

    val targets = mutableListOf<Target>()
    if (settings.models) {
        targets += KotlinTarget(
            outDirectory = kotlinOut.pathString,
            includes = listOf("meshtastic.*"),
            // Oneof fields become nullable properties on the parent message, the shape every consumer is written against.
            oneofMode = OneofMode.FLAT,
            // Required by buildersOnly: with copies off, a repeated field initializes from its own name.
            makeImmutableCopies = true,
            // Construct through Builder only, so an added proto field stays binary compatible.
            buildersOnly = true,
        )
        targets += CustomTarget(
            outDirectory = metadataOut.pathString,
            schemaHandlerFactory = FieldMetadataRegistryHandlerFactory(
                settings.protobufsVersion.also(::requireValidProtobufsVersion),
            ),
        )
    }
    if (settings.serializers) {
        targets += CustomTarget(
            outDirectory = serializersOut.pathString,
            schemaHandlerFactory = KotlinxSerializersHandlerFactory(),
        )
    }
    WireRun(
        sourcePath = listOf(Location.get(protoWorkDir.pathString)),
        targets = targets,
    ).execute(FileSystem.SYSTEM, WireLogger.NONE)
}
