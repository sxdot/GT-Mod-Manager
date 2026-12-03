cmake_minimum_required(VERSION 3.21)
project(GTModManager VERSION 0.1.0 LANGUAGES CXX)

find_package(Qt6 6.4 REQUIRED COMPONENTS Widgets Network)
qt_add_executable(gtmodmanager WIN32
    main.cpp
    gameprofiles.cpp
    gameprofiles.h
)
target_compile_features(gtmodmanager PRIVATE cxx_std_17)
target_link_libraries(gtmodmanager PRIVATE Qt6::Widgets Qt6::Network)
