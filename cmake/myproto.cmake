add_subdirectory(3rdparty/simple-protobuf)

spb_protobuf_generate_cpp(PROTO_SRCS PROTO_HDRS core/gen/libcore.proto)

add_library(myproto STATIC ${PROTO_SRCS} ${PROTO_HDRS})
target_link_libraries(myproto
        PUBLIC
        spb-proto
        )

# Crown: the Crown* methods of core/crown/api/crown.proto, on the same channel (ADR 0001).
spb_protobuf_generate_cpp(CROWN_PROTO_SRCS CROWN_PROTO_HDRS core/crown/api/crown.proto)
target_sources(myproto PRIVATE ${CROWN_PROTO_SRCS} ${CROWN_PROTO_HDRS})

# Crown: the CrownTelemetry* methods of core/crown/api/telemetry.proto, on the same channel (FolkiDevv/CrownDesktop#96).
spb_protobuf_generate_cpp(CROWN_TELEMETRY_PROTO_SRCS CROWN_TELEMETRY_PROTO_HDRS core/crown/api/telemetry.proto)
target_sources(myproto PRIVATE ${CROWN_TELEMETRY_PROTO_SRCS} ${CROWN_TELEMETRY_PROTO_HDRS})
