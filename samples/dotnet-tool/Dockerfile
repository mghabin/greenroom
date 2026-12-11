# Greenroom's .NET reference tool, built on LtiAdvantage. Build from the repository root:
#   docker build -f samples/dotnet-tool/Dockerfile -t greenroom-dotnet-tool .
FROM mcr.microsoft.com/dotnet/sdk:10.0@sha256:aff8e56307cc2389d1b07d60a2d9512402361d445be6e24630e1edf89ae50bcd AS build
WORKDIR /src
COPY samples/dotnet-tool/ ./
# packages.lock.json pins every package by hash (SAFE-07).
RUN dotnet restore DotnetTool.csproj --locked-mode
RUN dotnet publish DotnetTool.csproj -c Release -o /out --no-restore

FROM mcr.microsoft.com/dotnet/aspnet:10.0@sha256:e4f02c02f087efd118ac2d279306df7ef2c686945dd9e42e53a5666564830cd7
WORKDIR /app
COPY --from=build /out ./
ENV ASPNETCORE_URLS=http://+:3000
EXPOSE 3000
ENTRYPOINT ["dotnet", "DotnetTool.dll"]
