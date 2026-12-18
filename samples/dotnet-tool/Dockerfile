# Greenroom's .NET reference tool, built on LtiAdvantage. Build from the repository root:
#   docker build -f samples/dotnet-tool/Dockerfile -t greenroom-dotnet-tool .
FROM mcr.microsoft.com/dotnet/sdk:10.0@sha256:1c547a334138af68cb39bc40ac7cb312d805818994691ac7bd4548340947a0fa AS build
WORKDIR /src
COPY samples/dotnet-tool/ ./
# packages.lock.json pins every package by hash (SAFE-07).
RUN dotnet restore DotnetTool.csproj --locked-mode
RUN dotnet publish DotnetTool.csproj -c Release -o /out --no-restore

FROM mcr.microsoft.com/dotnet/aspnet:10.0@sha256:a84a78a01d38f9fe54058562a507c0fc24f9193625a4d3df124755a985d14d72
WORKDIR /app
COPY --from=build /out ./
ENV ASPNETCORE_URLS=http://+:3000
EXPOSE 3000
ENTRYPOINT ["dotnet", "DotnetTool.dll"]
