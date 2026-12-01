local function f()
    local sum=0
    for i=1,10 do
        if i>0 then
            local rec={x=i,y=10,meta={weight=2}}
            sum=sum+rec.x+rec.y+rec.meta.weight
            sum=sum+rec.x+rec.y+rec.meta.weight
        end
    end
    return sum
end
return f()
